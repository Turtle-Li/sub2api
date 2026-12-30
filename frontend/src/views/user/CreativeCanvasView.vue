<template>
  <AppLayout>
    <section class="cc-workspace" :class="{ 'is-focus-mode': focusMode }" aria-label="无限画布工作区">
      <BoardTopbar
        ref="topbarRef"
        v-model:view-mode="viewMode"
        @open-batch-keyframes="openBatchKeyframes()"
        :boards="editor.boards.value"
        :board="editor.board.value"
        :title="editor.title.value"
        :dirty="editor.dirty.value"
        :busy="editor.busy.value"
        :loading="initialLoading"
        :saving="editor.saving.value"
        :conflict="editor.conflict.value"
        :save-error-kind="editor.saveErrorKind.value"
        :save-unconfirmed="editor.saveUnconfirmed.value"
        :last-saved-at="editor.lastSavedAt.value"
        :has-saved-in-session="editor.hasSavedInSession.value"
        :focus-mode="focusMode"
        :director-open="directorOpen"
        :can-undo="editor.canUndo.value"
        :can-redo="editor.canRedo.value"
        :can-create-draft="Boolean(activeBranchSourceId)"
        :create-draft-label="topbarCreateLabel"
        :can-compare="Boolean(compareTargetNodeId)"
        :completed-shot-count="storyboardShots.length"
        :draft-count="totalVideoDraftCount"
        :batch-running="batchRender.running.value"
        :searchable-nodes="searchableNodes"
        @select-board="handleSelectBoard"
        @open-switcher="switcherModalOpen = true"
        @open-create="createModalOpen = true"
        @open-import="openAssetImport"
        @rename="editor.rename"
        @add-note="handleAddNote"
        @add-group="handleAddGroup"
        @auto-layout="handleAutoLayout"
        @open-batch-queue="openBatchQueue()"
        @open-batch-voiceover="openBatchVoiceover()"
        @open-reel="handleOpenReel"
        @open-export-drawer="openExportDrawer('clips')"
        @open-bgm-studio="openExportDrawer('bgm')"
        @toggle-director="toggleDirectorDock"
        @create-draft="handleCreateDraftFromTopbar"
        @add-root-draft="handleAddRootDraft"
        @compare="handleCompareFromTopbar"
        @undo="editor.undo()"
        @redo="editor.redo()"
        @save="handleSave"
        @reload-board="handleReloadBoard"
        @toggle-focus="focusMode = !focusMode"
        @delete-board="handleDeleteBoard"
        @locate-node="handleLocateNode"
        @menu-opened="stageRef?.closeContextMenu()"
        @open-library="handleOpenLibrary"
      >
        <template #video-breakdown="{ boardId }">
          <RouterLink class="cc-more-item" role="menuitem" :to="{ path: '/video-breakdown', query: { board: boardId } }">
            {{ $t('videoBreakdown.entry') }} ↗
          </RouterLink>
        </template>
      </BoardTopbar>

      <LibraryHandoffBanner
        v-if="libraryHandoff"
        :handoff="libraryHandoff"
        :auto-filled="libraryAutoFilled"
        :summary="canvasHandoffSummary"
        can-apply
        @apply-prompt="applyCanvasHandoffPrompt"
        @close="libraryHandoff = null"
      />

      <div v-if="editor.conflict.value" class="cc-banner" role="alert">
        <span>此画布在另一处更新 · 本次修改已保留，未覆盖服务端新版本。</span>
        <button type="button" class="cc-btn is-sm" :disabled="editor.busy.value || editor.saving.value" @click="handleReloadBoard">
          重新加载最新画布
        </button>
      </div>

      <div v-else-if="editor.error.value" class="cc-banner is-error" role="alert">
        <span>{{ editor.error.value }}</span>
        <div class="cc-banner-actions">
          <button type="button" class="cc-btn is-sm" :disabled="editor.busy.value || editor.saving.value" @click="handleRetry">
            {{ editor.board.value && (editor.dirty.value || editor.saveUnconfirmed.value) ? '重试保存' : '重试' }}
          </button>
          <button
            v-if="editor.board.value && editor.saveUnconfirmed.value"
            type="button"
            class="cc-btn is-sm"
            :disabled="editor.busy.value || editor.saving.value"
            @click="handleReloadBoard"
          >
            重新加载最新画布
          </button>
        </div>
      </div>

      <div v-else-if="noticeMessage" class="cc-banner" role="status" aria-live="polite">
        <span>{{ noticeMessage }}</span>
        <div class="cc-banner-actions">
          <button
            v-for="act in noticeActions"
            :key="act.label"
            type="button"
            class="cc-btn is-sm"
            :class="{ 'is-primary': act.primary }"
            @click="runNoticeAction(act)"
          >
            {{ act.label }}
          </button>
          <button type="button" class="cc-btn is-sm" @click="clearNotice">
            知道了
          </button>
        </div>
      </div>

      <div v-else-if="batchRender.active.value" class="cc-banner cc-batch-run-banner" role="status" aria-live="polite">
        <div class="cc-batch-run-head">
          <span class="cc-batch-run-summary">
            <strong>批量生成（{{ batchRender.modelLabel.value }}）</strong>：
            已完成 {{ batchRender.summary.value.completed }} / {{ batchRender.summary.value.total }}
            <template v-if="batchRender.summary.value.inProgress > 0">
              · 生成中 {{ batchRender.summary.value.inProgress }}
            </template>
            <template v-if="batchRender.summary.value.waiting > 0">
              · 等待 {{ batchRender.summary.value.waiting }}
            </template>
            <template v-if="batchRender.summary.value.failed > 0">
              · 失败 {{ batchRender.summary.value.failed }}
            </template>
            <template v-if="batchRender.summary.value.uncertain > 0">
              · 待核对 {{ batchRender.summary.value.uncertain }}
            </template>
            <template v-if="batchRender.paused.value"> · 已暂停</template>
          </span>
          <div class="cc-banner-actions">
            <button
              type="button"
              class="cc-btn is-sm"
              @click="batchRender.expanded.value = !batchRender.expanded.value"
            >
              {{ batchRender.expanded.value ? '收起进度' : '查看详情' }}
            </button>
            <button
              v-if="batchRender.running.value && !batchRender.paused.value && batchRender.summary.value.waiting > 0"
              type="button"
              class="cc-btn is-sm"
              @click="batchRender.pause()"
            >
              暂停
            </button>
            <button
              v-if="batchRender.paused.value"
              type="button"
              class="cc-btn is-sm is-primary"
              @click="batchRender.resume()"
            >
              继续
            </button>
            <button
              v-if="batchRender.running.value && batchRender.summary.value.waiting > 0"
              type="button"
              class="cc-btn is-sm"
              @click="batchRender.stopPending()"
            >
              停止剩余
            </button>
            <button
              v-if="batchRender.summary.value.done"
              type="button"
              class="cc-btn is-sm"
              @click="batchRender.dismiss()"
            >
              关闭
            </button>
          </div>
        </div>
        <p v-if="batchRender.runError.value" class="cc-batch-run-err">{{ batchRender.runError.value }}</p>
        <ul v-if="batchRender.expanded.value" class="cc-batch-run-list">
          <li v-for="item in batchRender.items.value" :key="item.nodeId" class="cc-batch-run-item">
            <button type="button" class="cc-batch-run-locate" @click="handleLocateNode(item.nodeId)">
              {{ item.title }}
            </button>
            <span class="cc-pill" :class="batchItemToneClass(item.status)">
              {{ batchItemStatusLabel(item.status, item.upstreamTitle) }}
            </span>
            <small v-if="item.error" class="cc-batch-run-item-err" :title="item.error">{{ item.error }}</small>
            <button
              v-if="item.retryable && item.status !== 'uncertain'"
              type="button"
              class="cc-btn is-sm"
              @click="batchRender.retryItem(item.nodeId)"
            >
              重试
            </button>
          </li>
        </ul>
      </div>

      <div v-else-if="pendingBatchQueueIds.length > 0" class="cc-banner cc-batch-queue-banner" role="status" aria-live="polite">
        <span v-if="pendingBatchQueueHeadNode">
          待确认分镜队列（剩 {{ pendingBatchQueueIds.length }} 镜）：下一镜「{{ pendingBatchQueueHeadNode.title || '视频分镜' }}」
        </span>
        <span v-else>
          待确认分镜队列（剩 {{ pendingBatchQueueIds.length }} 镜）：队首分镜已从画布移除
        </span>
        <div class="cc-banner-actions">
          <button
            v-if="pendingBatchQueueHeadNode"
            type="button"
            class="cc-btn is-sm is-primary"
            @click="advancePendingBatchQueue"
          >
            去工作台确认下一镜
          </button>
          <button
            v-else
            type="button"
            class="cc-btn is-sm is-primary"
            @click="skipMissingBatchQueueHead"
          >
            跳过已移除队首
          </button>
          <button type="button" class="cc-btn is-sm" @click="clearPendingBatchQueue">
            清空队列
          </button>
        </div>
      </div>

      <div v-if="initialLoading" class="cc-stage-wrap cc-stage-loading" aria-busy="true">
        <span role="status">正在加载画布…</span>
      </div>
      <BoardEmptyState
        v-else-if="!editor.board.value"
        :boards="editor.boards.value"
        :busy="editor.busy.value"
        :error="editor.error.value"
        @open-board="handleSelectBoard"
        @open-switcher="switcherModalOpen = true"
        @create-board="handleCreateBoard"
        @retry="handleRetry"
      />

      <div v-else class="cc-stage-wrap cc-stage-host"
        :class="{ 'is-inspector-open': inspectorOpen && selectedNode, 'has-inspector-trigger': selectedNode && !inspectorOpen }">
        <StoryboardTableView
          v-if="tableViewMounted"
          :key="editor.board.value.id"
          :class="{ 'is-stage-hidden': viewMode !== 'table' }"
          :aria-hidden="viewMode !== 'table' || undefined"
          :inert="viewMode !== 'table' || undefined"
          :doc="editor.doc.value"
          :board="editor.board.value"
          :thumb-cache="thumbCache"
          :character-bundles="characterBundles"
          :selected-id="selectedNodeId"
          @change-node="editor.changeNode"
          @commit-edit="editor.commit()"
          @open-batch-keyframes="openBatchKeyframes"
          @open-batch-queue="openBatchQueue"
          @open-batch-voiceover="openBatchVoiceover"
          @preview-image="handlePreviewImage"
          @inspect-draft="handleInspectDraft"
          @locate-node="handleLocateNode"
          @open-director="openDirectorForStoryboard"
        />
        <BoardStage
          ref="stageRef"
          class="cc-stage-canvas-layer"
          :class="{ 'is-stage-hidden': viewMode !== 'canvas' }"
          :aria-hidden="viewMode !== 'canvas' || undefined"
          :inert="viewMode !== 'canvas' || undefined"
          :board-id="editor.board.value.id"
          :doc="editor.doc.value"
          :assets="editor.board.value.assets"
          :inputs="editor.board.value.inputs"
          :attempts="editor.board.value.attempts"
          :selected-node-id="selectedNodeId"
          :requested-selection="multiSelectedIds"
          :selected-edge-id="selectedEdgeId"
          :inspector-open="inspectorOpen && Boolean(selectedNode)"
          :has-overlay-open="hasAnyModalOpen || viewMode !== 'canvas'"
          :poster-cache="posterCache"
          :poster-revision="posterRevision"
          :durations="durations"
          :thumb-cache="thumbCache"
          @select-node="handleSelectNode"
          @select-edge="handleSelectEdge"
          @selection-change="handleSelectionChange"
          @move-nodes="editor.moveNodes"
          @connect="editor.connect"
          @remove-edge="handleRemoveEdge"
          @new-draft-at="handleNewDraftAt"
          @add-root-draft-at="handleAddRootDraftAt"
          @add-note-at="handleAddNoteAt"
          @add-group-at="handleAddGroupAt"
          @open-import-at="openAssetImport"
          @create-draft="handleCreateDraft"
          @compare="openCompareModal"
          @open-in-video-studio="handleOpenInVideoStudio"
          @pin-take="editor.pin"
          @preview-job="handlePreviewJob"
          @preview-image="handlePreviewImage"
          @inspect-draft="handleInspectDraft"
          @update-title="handleUpdateTitle"
          @update-prompt="handleUpdatePrompt"
          @update-style="handleUpdateStyle"
          @duplicate-nodes="handleDuplicateNodes"
          @align-nodes="handleAlignNodes"
          @remove-nodes="handleRemoveNodes"
          @open-batch-queue="openBatchQueue"
          @commit-edit="editor.commit()"
          @change-viewport="editor.changeViewport"
        />
        <template v-if="viewMode === 'canvas'">
          <div
            v-if="editor.doc.value.nodes.length === 0"
            class="cc-empty-stage-guide"
            role="region"
            aria-label="空白画布快捷入口"
          >
            <div class="cc-empty-stage-card">
              <div class="cc-empty-stage-grid is-four">
                <button type="button" class="cc-start-tile is-director" @click="openDirectorForStoryboard">
                  <span class="cc-start-icon" aria-hidden="true">
                    <svg viewBox="0 0 24 24" fill="currentColor">
                      <path d="M12 2.5 14.4 9.6 21.5 12 14.4 14.4 12 21.5 9.6 14.4 2.5 12 9.6 9.6Z" />
                    </svg>
                  </span>
                  <span class="cc-start-title">AI 一句话分镜</span>
                </button>
                <button type="button" class="cc-start-tile is-draft" @click="handleAddRootDraft">
                  <span class="cc-start-icon" aria-hidden="true">
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M12 20h9" />
                      <path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z" />
                    </svg>
                  </span>
                  <span class="cc-start-title">文字分镜</span>
                </button>
                <button type="button" class="cc-start-tile is-image" @click="openAssetImport('image')">
                  <span class="cc-start-icon" aria-hidden="true">
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                      <rect x="3" y="3" width="18" height="18" rx="3" />
                      <circle cx="9" cy="9" r="1.8" />
                      <path d="m21 15-4.5-4.5a2 2 0 0 0-2.8 0L6 18" />
                    </svg>
                  </span>
                  <span class="cc-start-title">导入原图</span>
                </button>
                <button type="button" class="cc-start-tile is-video" @click="openAssetImport('video')">
                  <span class="cc-start-icon" aria-hidden="true">
                    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                      <rect x="2.5" y="4.5" width="19" height="15" rx="3" />
                      <path d="m10 9 5 3-5 3V9Z" fill="currentColor" stroke="none" />
                    </svg>
                  </span>
                  <span class="cc-start-title">导入成片</span>
                </button>
              </div>
            </div>
          </div>

          <nav
            v-if="selectedNode && selectedUpstreamChain.length && !inspectorOpen"
            class="cc-lineage-hud"
            aria-label="当前节点上游溯源"
          >
            <span class="cc-lineage-hud-label">上游：</span>
            <template v-for="(anc, idx) in selectedUpstreamChain" :key="anc.id">
              <button
                type="button"
                class="cc-upstream-chip"
                @click="handleLocateNode(anc.id)"
              >
                {{ anc.title || '上游节点' }}
              </button>
              <span v-if="idx < selectedUpstreamChain.length - 1" class="cc-upstream-sep" aria-hidden="true">→</span>
            </template>
            <button
              type="button"
              class="cc-btn is-sm"
              @click="handleLocateNode(selectedUpstreamChain[selectedUpstreamChain.length - 1].id)"
            >
              定位上一镜
            </button>
          </nav>

        </template>
        <Transition name="cc-panel">
          <CanvasInspector
            v-if="inspectorOpen && selectedNode"
            :board-id="editor.board.value.id"
            :node="selectedNode"
            :asset="editor.board.value.assets[selectedNode.id]"
            :resolved-input="editor.board.value.inputs?.[selectedNode.id]"
            :source-node="selectedSourceNode"
            :incoming-media-edges="selectedIncomingMediaEdges"
            :upstream-chain="selectedUpstreamChain"
            :provenance-detail="selectedProvenanceDetail"
            :compare-parent-id="selectedCompareParentId"
            :branch-count="selectedBranchCount"
            :takes="selectedTakes"
            :durations="durations"
            :director-busy="director.isRunning.value"
            :prepare-digital-human-bind="prepareDigitalHumanBind"
            @close="closeInspector"
            @media-tool="openMediaTool"
            @locate-node="handleLocateNode"
            @update-title="handleUpdateTitle"
            @update-prompt="handleUpdatePrompt"
            @update-characters="handleUpdateCharacters"
            @update-shot-fields="editor.changeNode"
            @update-narration="handleUpdateNarration"
            @set-voiceover-audio="handleSetVoiceoverAudio"
            @open-batch-voiceover="openBatchVoiceover"
            @digital-human-submitted="handleDigitalHumanSubmitted"
            @update-style="handleUpdateStyle"
            @commit-edit="editor.commit()"
            @create-draft="handleCreateDraft"
            @compare="openCompareModal"
            @open-in-video-studio="handleOpenInVideoStudio"
            @pin-take="editor.pin"
            @preview-job="handlePreviewJob"
            @preview-image="handlePreviewImage"
            @duplicate-node="id => handleDuplicateNodes([id])"
            @remove-edge="handleRemoveEdge"
            @remove-node="handleRemoveNode"
            @ai-polish="handleInspectorAiPolish"
          />
        </Transition>
          <button
            v-if="selectedNode && !inspectorOpen"
            type="button"
            class="cc-btn is-primary cc-inspector-trigger"
            aria-label="打开节点属性面板"
            @click="openInspectorForSelected"
          >
            属性 · {{ selectedNode.title || '已选节点' }}
          </button>

          <CanvasDirectorDock
            ref="directorDockRef"
            :key="editor.board.value?.id"
            :character-bundles="characterBundles"
            :add-scene-anchor="addSceneAnchor"
            @character-created="refreshCharacters"
            :open="directorOpen"
            :director="director"
            :selected-node="selectedNode"
            :selected-node-ids="directorSelectedNodeIds"
            :board-nodes="editor.doc.value.nodes"
            :board-edges="editor.doc.value.edges"
            @close="directorOpen = false"
            @focus-group="handleLocateNode"
            @open-batch-keyframes="openBatchKeyframes"
            @open-batch-queue="openBatchQueue"
            @open-batch-voiceover="openBatchVoiceover"
            @open-export-drawer="openExportDrawer('clips')"
            @apply-node-prompt="handleApplyDirectorPrompt"
            @create-note-from-text="handleCreateNoteFromText"
            @create-draft-from-text="handleCreateDraftFromText"
            @reload-board="handleReloadBoard"
          />
      </div>
    </section>

    <BranchCompareModal
      :open="Boolean(compareParentNode)"
      :heading="compareParentNode?.title || '同源分镜'"
      :source-thumb-url="compareSourceThumbUrl"
      :branches="compareEntries"
      :poster-cache="posterCache"
      :poster-revision="posterRevision"
      :durations="durations"
      @close="compareParentId = null"
      @pin-take="editor.pin"
      @open-in-video-studio="handleOpenInVideoStudio"
      @preview-job="handlePreviewJob"
    />

    <BoardCreateModal
      :open="createModalOpen"
      :busy="editor.busy.value"
      @close="createModalOpen = false"
      @confirm="handleCreateBoard"
    />

    <BoardSwitcherModal
      :open="switcherModalOpen"
      :boards="editor.boards.value"
      :current-board-id="editor.board.value?.id"
      :current-document="editor.board.value ? editor.doc.value : null"
      :busy="editor.busy.value"
      @close="switcherModalOpen = false"
      @select-board="handleSelectBoard"
      @create-board="switcherModalOpen = false; createModalOpen = true"
      @duplicate-board="handleDuplicateBoard"
    />

    <ImageLightboxModal
      :open="Boolean(lightboxNode)"
      :node="lightboxNode"
      :available="lightboxAvailable"
      :user-id="authStore.user?.id"
      :thumb-cache="thumbCache"
      @close="lightboxNodeId = null"
      @create-draft="id => { lightboxNodeId = null; handleCreateDraft(id) }"
    />

    <StoryboardReelModal
      :open="reelOpen"
      :shots="storyboardShots"
      :poster-cache="posterCache"
      :initial-node-id="selectedNodeId"
      @close="reelOpen = false"
      @locate-node="id => { reelOpen = false; handleLocateNode(id) }"
    />

    <Teleport to="body">
      <Transition name="cc-dialog">
        <BatchKeyframeModal
          v-if="keyframesOpen && editor.board.value"
          :editor="editor"
          :get-owner-id="getOwnerId"
          :focus-ids="keyframeIds"
          :thumb-cache="thumbCache"
          @close="keyframesOpen = false"
          @open-batch-queue="openBatchQueue"
        />
      </Transition>
    </Teleport>

    <BatchRenderQueueModal
      :open="batchQueueOpen"
      :doc="editor.doc.value"
      :board="editor.board.value"
      :shots="batchQueueShots"
      :completed-map="completedDraftMap"
      :blocked-reasons="batchQueueBlockedReasons"
      :starting="batchRenderStarting"
      :start-error="batchRenderStartError"
      :batch-running="batchRender.running.value"
      @close="closeBatchQueue"
      @start-queue="handleStartBatchQueue"
      @start-batch-render="handleStartBatchRender"
    />

    <BatchVoiceoverModal
      v-if="editor.board.value"
      :open="batchVoiceoverOpen"
      :board-id="editor.board.value.id"
      :nodes="editor.doc.value.nodes"
      :focus-ids="batchVoiceoverShotIds"
      :character-bundles="characterBundles"
      :characters-loading="charactersLoading"
      @close="closeBatchVoiceover"
      @update-narration="handleUpdateNarration"
      @generated="handleBatchVoiceoverGenerated"
      @commit-edit="editor.commit()"
    />

    <AssemblyExportDrawer
      v-if="editor.board.value"
      :key="editor.board.value.id"
      :board-revision="editor.board.value.revision"
      :open="exportDrawerOpen"
      :board-id="editor.board.value.id"
      :board-title="editor.title.value"
      :shots="assemblySourceShots"
      :initial-assembly="editor.doc.value.assembly"
      :initial-tab="exportDrawerInitialTab"
      @close="exportDrawerOpen = false"
      @open-reel="exportDrawerOpen = false; reelOpen = true"
    />

    <MediaToolsQuickModal v-if="quick" :initial-tool="quick.tool" :source="quick.source" :on-save-to-asset="saveResult"
      canvas-hint @close="quick = null" />
    <CanvasAssetImportModal
      :open="importModalOpen"
      :initial-tab="importModalTab"
      :user-id="authStore.user?.id"
      :busy="editor.busy.value || editor.saving.value"
      @close="importModalOpen = false"
      @import-image="handleImportImage"
      @import-video="handleImportVideo"
      @import-character="handleImportCharacter"
    />

    <CanvasConfirmModal
      :open="confirmState.open"
      :title="confirmState.title"
      :message="confirmState.message"
      :confirm-text="confirmState.confirmText"
      :danger="confirmState.danger"
      :busy="editor.busy.value"
      @confirm="resolveConfirm(true)"
      @cancel="resolveConfirm(false)"
    />

    <VideoDelivery
      ref="deliveryRef"
      :mobile="isMobile"
      :cache="posterCache"
      :durations="durations"
      :jobs="deliveryJobs"
      :allow-reuse="false"
      :canvas-context="deliveryCanvasContext"
      @expired="handleJobExpired"
    />
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useAuthStore } from '@/stores/auth'
import { videoStudio, type VideoJob } from '@/features/video-studio/api'
import type { MediaTool } from '@/api/mediaTools'
import MediaToolsQuickModal from '@/features/media-tools/MediaToolsQuickModal.vue'
import { originalSource, personalAssetSaver, type QuickTool } from '@/features/media-tools/media'
import VideoDelivery, { type DeliveryCanvasContext } from '@/features/video-studio/VideoDelivery.vue'
import { createWorkspaceDurationStore, measuredDurationMs } from '@/features/video-studio/mediaDuration'
import { createVideoPosterCache } from '@/features/video-studio/posterCache'
import '@/features/creative-canvas/canvas.css'
import BoardCreateModal, { type CanvasTemplateId } from '@/features/creative-canvas/BoardCreateModal.vue'
import BoardEmptyState from '@/features/creative-canvas/BoardEmptyState.vue'
import StoryboardTableView from '@/features/creative-canvas/StoryboardTableView.vue'
import BatchKeyframeModal from '@/features/creative-canvas/BatchKeyframeModal.vue'
import BoardStage from '@/features/creative-canvas/BoardStage.vue'
import BoardSwitcherModal from '@/features/creative-canvas/BoardSwitcherModal.vue'
import BoardTopbar, { type SearchableNodeEntry } from '@/features/creative-canvas/BoardTopbar.vue'
import AssemblyExportDrawer, { type AssemblySourceShot } from '@/features/creative-canvas/AssemblyExportDrawer.vue'
import BatchRenderQueueModal from '@/features/creative-canvas/BatchRenderQueueModal.vue'
import BatchVoiceoverModal from '@/features/creative-canvas/BatchVoiceoverModal.vue'
import { audioStudioApi, type CanvasAudioAsset } from '@/features/creative-canvas/audioApi'
import BranchCompareModal from '@/features/creative-canvas/BranchCompareModal.vue'
import CanvasAssetImportModal from '@/features/creative-canvas/CanvasAssetImportModal.vue'
import CanvasConfirmModal from '@/features/creative-canvas/CanvasConfirmModal.vue'
import CanvasDirectorDock from '@/features/creative-canvas/CanvasDirectorDock.vue'
import CanvasInspector from '@/features/creative-canvas/CanvasInspector.vue'
import { digitalAssetAPI } from '@/api/digitalAsset'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import type { PolishActionId, ScriptScene } from '@/features/creative-canvas/directorProtocol'
import ImageLightboxModal from '@/features/creative-canvas/ImageLightboxModal.vue'
import StoryboardReelModal from '@/features/creative-canvas/StoryboardReelModal.vue'
import { useCanvasDirector } from '@/features/creative-canvas/useCanvasDirector'
import type { StudioOriginal } from '@/features/image-studio/workspaceAPI'
import {
  canRemoveNodes,
  createCanvasUuid,
  emptyCanvasDocument,
  findDerivedDraftNodes,
  findIncomingMediaEdges,
  findParentMediaEdge,
  findSourceImageNode,
  findUpstreamChain,
  getNodeDimensions,
  isCanvasUuid,
  resolveDraftLineage,
  sanitizeDocument,
} from '@/features/creative-canvas/document'
import {
  readCanvasBatchQueue,
  writeCanvasBatchQueue,
} from '@/features/creative-canvas/handoff'
import { createCanvasImageThumbCache } from '@/features/creative-canvas/imageThumbCache'
import {
  buildBranchLabelMap,
  buildCompareEntries,
  buildStoryboardChain,
  buildTakesForDraft,
  collectBoardVideoJobs,
  describeDraftProvenance,
  hasInFlightBoardVideoJobs,
  resolveCompareImageId,
} from '@/features/creative-canvas/screenModel'
import type {
  CanvasDocument,
  CanvasNodeColor,
  CanvasNodeDoc,
} from '@/features/creative-canvas/types'
import { resolveContinuationTake } from '@/features/creative-canvas/upstreamAdapter'
import {
  useCanvasBatchRender,
  type BatchRenderItemStatus,
  type BatchRenderStartInput,
} from '@/features/creative-canvas/useCanvasBatchRender'
import { useCanvasEditor } from '@/features/creative-canvas/useCanvasEditor'
import { buildStoryboardDocumentFromPrompt } from '@/features/creative-canvas/useCanvasDocOps'
import LibraryHandoffBanner from '@/features/library/LibraryHandoffBanner.vue'
import { consumeLibraryWorkbenchHandoff, type LibraryWorkbenchHandoff } from '@/features/library/handoff'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const editor = useCanvasEditor()
const initialLoading = computed(() => !editor.board.value && editor.busy.value && !editor.error.value)
const libraryHandoff = ref<LibraryWorkbenchHandoff | null>(null)
const libraryAutoFilled = ref(false)
const canvasHandoffSummary = ref('')
let canvasHandoffApplied = false

const posterCache = shallowRef(createVideoPosterCache())
const durations = createWorkspaceDurationStore()
const thumbCache = shallowRef(createCanvasImageThumbCache(authStore.user?.id))
const posterRevision = ref(0)

const topbarRef = ref<InstanceType<typeof BoardTopbar>>()
const stageRef = ref<InstanceType<typeof BoardStage>>()
const deliveryRef = ref<InstanceType<typeof VideoDelivery>>()
const directorDockRef = ref<InstanceType<typeof CanvasDirectorDock>>()
const selectedNodeId = ref<string | null>(null)
const selectedEdgeId = ref<string | null>(null)
const multiSelectedIds = ref<string[]>([])
const inspectorOpen = ref(false)
const directorOpen = ref(false)
const viewMode = ref<'canvas' | 'table'>('canvas')
const tableViewMounted = ref(false)
watch(viewMode, mode => {
  if (mode === 'table') tableViewMounted.value = true
})
const getOwnerId = () => authStore.user?.id
const keyframesOpen = ref(false)
const keyframeIds = ref<string[]>()
function openBatchKeyframes(ids?: string[]) {
  keyframeIds.value = ids ? [...ids] : undefined
  keyframesOpen.value = true
}
const batchQueueOpen = ref(false)
const batchQueueShotIds = ref<string[]>([])
const batchVoiceoverOpen = ref(false)
const characterBundles = shallowRef<CharacterCardBundle[]>([])
const charactersLoading = ref(false)
let characterRequest = 0
const batchVoiceoverShotIds = ref<string[]>([])
const exportDrawerOpen = ref(false)
const exportDrawerInitialTab = ref<'clips' | 'bgm' | 'subtitles' | 'overlays'>('clips')

function openExportDrawer(tab: 'clips' | 'bgm' | 'subtitles' | 'overlays' = 'clips'): void {
  exportDrawerInitialTab.value = tab
  exportDrawerOpen.value = true
}
const pendingBatchQueueIds = ref<string[]>([])
const batchRenderStarting = ref(false)
const batchRenderStartError = ref('')

const batchRender = useCanvasBatchRender({
  getBoard: () => editor.board.value,
  getDoc: () => editor.doc.value,
  getUserId: () => authStore.user?.id ?? null,
  hasConflict: () => editor.conflict.value,
  hasPendingSave: () => Boolean(editor.dirty.value || editor.saving.value || editor.saveUnconfirmed.value),
  saveBoard: () => editor.save(),
  refreshBoardSilently: () => editor.refreshBoardSilently(),
  pinEdgeTakeId: (sourceId, targetId, takeId) => editor.pinEdgeTakeId(sourceId, targetId, takeId),
  onNotice: msg => showNotice(msg),
})

const totalVideoDraftCount = computed(
  () => editor.doc.value.nodes.filter(n => n.kind === 'video-draft').length,
)
const focusMode = ref(false)
const compareParentId = ref<string | null>(null)
const lightboxNodeId = ref<string | null>(null)
const reelOpen = ref(false)
const createModalOpen = ref(false)
const switcherModalOpen = ref(false)
const importModalOpen = ref(false)
const importModalTab = ref<'image' | 'video'>('image')
interface BannerNoticeAction {
  readonly label: string
  readonly primary?: boolean
  readonly run: () => void
}

const noticeMessage = ref('')
const noticeActions = ref<readonly BannerNoticeAction[]>([])
let noticeTimer: ReturnType<typeof setTimeout> | null = null
let pendingFitBoardId: string | null = null

function clearNotice() {
  if (noticeTimer !== null) {
    clearTimeout(noticeTimer)
    noticeTimer = null
  }
  noticeMessage.value = ''
  noticeActions.value = []
}

function showNotice(message: string, actions: readonly BannerNoticeAction[] = []) {
  clearNotice()
  noticeMessage.value = message
  noticeActions.value = actions
  noticeTimer = setTimeout(() => {
    noticeTimer = null
    noticeMessage.value = ''
    noticeActions.value = []
  }, actions.length ? 9000 : 4500)
}

function runNoticeAction(action: BannerNoticeAction) {
  clearNotice()
  action.run()
}

function fitStageAll() {
  const stage = stageRef.value as (InstanceType<typeof BoardStage> & { fitAll?: () => void }) | undefined
  stage?.fitAll?.()
}

function scheduleStageViewport(fn: () => void) {
  void nextTick(() => {
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(() => fn())
    } else {
      fn()
    }
  })
}
const confirmState = ref<{
  open: boolean
  title: string
  message: string
  confirmText: string
  danger: boolean
}>({
  open: false,
  title: '',
  message: '',
  confirmText: '确认',
  danger: false,
})
let confirmResolver: ((ok: boolean) => void) | null = null

function askConfirm(opts: { title: string; message: string; confirmText?: string; danger?: boolean }): Promise<boolean> {
  if (confirmResolver) {
    confirmResolver(false)
    confirmResolver = null
  }
  confirmState.value = {
    open: true,
    title: opts.title,
    message: opts.message,
    confirmText: opts.confirmText || '确认',
    danger: Boolean(opts.danger),
  }
  return new Promise(resolve => {
    confirmResolver = resolve
  })
}

function resolveConfirm(ok: boolean) {
  confirmState.value.open = false
  const resolver = confirmResolver
  confirmResolver = null
  resolver?.(ok)
}

function openAssetImport(tab: 'image' | 'video') {
  if (!editor.board.value) return
  importModalTab.value = tab
  importModalOpen.value = true
}
const previewedJob = shallowRef<VideoJob | null>(null)
const deliveryCanvasContext = shallowRef<DeliveryCanvasContext | null>(null)
const isMobile = ref(typeof window !== 'undefined' ? window.innerWidth <= 768 : false)
let inspectorOpener: HTMLElement | null = null

const selectedNode = computed(() =>
  selectedNodeId.value
    ? editor.doc.value.nodes.find(n => n.id === selectedNodeId.value) ?? null
    : null,
)
const selectedSourceNode = computed(() =>
  selectedNode.value?.kind === 'video-draft'
    ? findSourceImageNode(editor.doc.value, selectedNode.value.id)
    : null,
)
const selectedIncomingMediaEdges = computed(() =>
  selectedNode.value?.kind === 'video-draft'
    ? findIncomingMediaEdges(editor.doc.value, selectedNode.value.id)
    : [],
)
const selectedUpstreamChain = computed(() =>
  selectedNode.value ? findUpstreamChain(editor.doc.value, selectedNode.value.id) : [],
)
const selectedProvenanceDetail = computed(() =>
  selectedNode.value?.kind === 'video-draft'
    ? describeDraftProvenance(editor.doc.value, selectedNode.value.id, editor.board.value?.attempts ?? []).detail
    : '无（纯文字草稿）',
)
const selectedCompareParentId = computed(() => {
  if (selectedNode.value?.kind !== 'video-draft') return null
  const parent = findParentMediaEdge(editor.doc.value, selectedNode.value.id)
  if (!parent) return null
  return findDerivedDraftNodes(editor.doc.value, parent.sourceNode.id).length > 1
    ? parent.sourceNode.id
    : null
})
const selectedBranchCount = computed(() =>
  selectedNode.value && selectedNode.value.kind !== 'note' && selectedNode.value.kind !== 'group'
    ? findDerivedDraftNodes(editor.doc.value, selectedNode.value.id).length
    : 0,
)
const selectedTakes = computed(() =>
  selectedNode.value?.kind === 'video-draft'
    ? buildTakesForDraft(selectedNode.value, editor.board.value?.attempts ?? [])
    : [],
)

const quick = shallowRef<QuickTool | null>(null)
const saveResult = computed(() => authStore.user?.id ? personalAssetSaver() : undefined)
watch([() => authStore.user?.id, () => editor.board.value?.id], () => { quick.value = null }, { flush: 'sync' })

function openMediaTool(nodeId: string, tool: MediaTool) {
  const node = selectedNode.value
  const owner = authStore.user?.id
  if (!owner || !node || node.id !== nodeId) return
  const asset = editor.board.value?.assets[nodeId]
  const audio = node.voiceover_audio_id
  if (tool !== 'transcribe') {
    if (node.image && asset?.available) quick.value = { tool, source: originalSource(node.image, owner) }
  } else if (audio) {
    quick.value = { tool, source: (_, signal) => audioStudioApi.fetchAssetBlob(audio, signal) }
  } else {
    const job = node.kind === 'video-draft' ? selectedTakes.value.find(take => take.isActive && !take.unavailable)?.job : asset?.available && asset.job
    if (job && job.status === 'completed') quick.value = { tool, source: (_, signal) => videoStudio.content(job.id, signal) }
  }
}

const activeBranchSourceId = computed(() => {
  const node = selectedNode.value
  if (!node || node.kind === 'note' || node.kind === 'group') return null
  if (node.kind === 'image') {
    return editor.board.value?.assets[node.id]?.available === true ? node.id : null
  }
  if (node.kind === 'video') {
    const asset = editor.board.value?.assets[node.id]
    return asset?.available === true && asset.job?.status === 'completed' ? node.id : null
  }
  if (resolveContinuationTake(node, editor.board.value?.attempts ?? [])) {
    return node.id
  }
  if (editor.board.value?.inputs?.[node.id]?.available === false) return null
  if (selectedSourceNode.value && editor.board.value?.assets[selectedSourceNode.value.id]?.available === false) {
    return null
  }
  return node.id
})

const topbarCreateLabel = computed(() => {
  const node = selectedNode.value
  if (!node || !activeBranchSourceId.value) return '+ 文字视频分镜'
  if (node.kind === 'image') return '+ 视频草稿'
  if (node.kind === 'video') return '+ 尾帧续镜'
  const take = resolveContinuationTake(node, editor.board.value?.attempts ?? [])
  if (take) return `+ v${take.takeNumber} 尾帧续镜`
  return '+ 沿用素材续镜'
})

const compareTargetNodeId = computed(() =>
  resolveCompareImageId(editor.doc.value, selectedNodeId.value),
)

const compareParentNode = computed(() =>
  compareParentId.value
    ? editor.doc.value.nodes.find(n => n.id === compareParentId.value && n.kind !== 'note' && n.kind !== 'group') ?? null
    : null,
)

const compareSourceThumbUrl = computed(() => {
  const parent = compareParentNode.value
  if (!parent || parent.kind !== 'image') return ''
  if (editor.board.value?.assets[parent.id]?.available === false) return ''
  const thumb = thumbCache.value.get(parent.image)
  return thumb.status === 'ready' ? thumb.url : ''
})

const compareEntries = computed(() =>
  compareParentNode.value
    ? buildCompareEntries(editor.doc.value, compareParentNode.value.id, editor.board.value?.attempts ?? [])
    : [],
)

const lightboxNode = computed(() =>
  lightboxNodeId.value
    ? editor.doc.value.nodes.find(n => n.id === lightboxNodeId.value && n.kind === 'image') ?? null
    : null,
)

const lightboxAvailable = computed(() =>
  Boolean(lightboxNode.value && editor.board.value?.assets[lightboxNode.value.id]?.available === true),
)

const storyboardShots = computed(() =>
  editor.board.value
    ? buildStoryboardChain(
        editor.doc.value,
        editor.board.value.attempts,
        editor.board.value.assets,
        selectedNodeId.value,
      )
    : [],
)

const assemblySourceShots = computed<readonly AssemblySourceShot[]>(() => {
  const nodeMap = new Map(editor.doc.value.nodes.map(n => [n.id, n]))
  return storyboardShots.value.map(shot => {
    const node = nodeMap.get(shot.nodeId)
    const measured = measuredDurationMs(shot.job, durations.get(shot.job.id))
    const fallbackMs = Math.max(1000, Math.round((Number(shot.job.seconds) || 5) * 1000))
    return {
      nodeId: shot.nodeId,
      videoId: shot.job.id,
      title: shot.nodeTitle || `镜 ${shot.shotNumber}`,
      durationMs: measured && measured > 0 ? measured : fallbackMs,
      narration: node?.narration,
      voiceoverAudioId: node?.voiceover_audio_id,
    }
  })
})

const hasAnyModalOpen = computed(() =>
  Boolean(
    quick.value ||
    compareParentId.value ||
      createModalOpen.value ||
      switcherModalOpen.value ||
      importModalOpen.value ||
      confirmState.value.open ||
      lightboxNodeId.value ||
      reelOpen.value ||
      keyframesOpen.value ||
      batchQueueOpen.value ||
      batchVoiceoverOpen.value ||
      exportDrawerOpen.value,
  ),
)

const directorSelectedNodeIds = computed<string[]>(() => {
  if (multiSelectedIds.value.length > 0) return [...multiSelectedIds.value]
  if (selectedNodeId.value) return [selectedNodeId.value]
  return []
})

const director = useCanvasDirector({
  getBoard: () => editor.board.value,
  getDoc: () => editor.doc.value,
  getNotes: () => editor.doc.value.nodes.filter(n => n.kind === 'note'),
  applyStoryboard: buildPayload => editor.applyStoryboard(buildPayload),
  applyDirectorPatch: buildPayload => editor.applyDirectorPatch(buildPayload),
  onApplied: created => {
    directorOpen.value = false
    const shotIds = [...created.shot_node_ids]
    const actions: BannerNoticeAction[] = []
    if (shotIds.length) {
      actions.push({ label: '先批量定帧首图', run: () => openBatchKeyframes(shotIds) })
      actions.push({
        label: '批量送往生成',
        primary: true,
        run: () => openBatchQueue(shotIds),
      })
    }
    if (editor.canUndo.value) {
      actions.push({
        label: '撤销',
        run: () => editor.undo(),
      })
    }
    actions.push({
      label: '继续调优',
      run: () => {
        director.mode.value = 'optimize'
        directorOpen.value = true
        void nextTick(() => directorDockRef.value?.focusInput())
      },
    })
    showNotice(`已落盘 1 组 ${shotIds.length} 个分镜（未触发扣费）。`, actions)
    const createdTotal = shotIds.length + created.anchor_node_ids.length + (created.group_id ? 1 : 0)
    const isSoleGroup = editor.doc.value.nodes.length <= createdTotal + 1
    scheduleStageViewport(() => {
      if (isSoleGroup || !created.group_id) {
        fitStageAll()
      } else {
        handleLocateNode(created.group_id)
      }
    })
  },
  onPatchApplied: applied => {
    directorOpen.value = false
    const parts: string[] = []
    if (applied.updated_node_ids.length) parts.push(`优化 ${applied.updated_node_ids.length} 项`)
    if (applied.created_anchor_ids.length) parts.push(`新增 ${applied.created_anchor_ids.length} 设定`)
    if (applied.created_shot_ids.length) parts.push(`续写 ${applied.created_shot_ids.length} 镜`)
    const summary = parts.length ? `已应用：${parts.join(' · ')}（⌘Z 可撤销）。` : '已应用导演调优方案（⌘Z 可撤销）。'
    const appendedIds = [...applied.created_shot_ids]
    const actions: BannerNoticeAction[] = []
    if (appendedIds.length) {
      actions.push({
        label: '批量送往生成',
        primary: true,
        run: () => openBatchQueue(appendedIds),
      })
    }
    if (editor.canUndo.value) {
      actions.push({
        label: '撤销',
        run: () => editor.undo(),
      })
    }
    actions.push({
      label: '打开 AI 导演',
      run: () => {
        director.mode.value = 'optimize'
        directorOpen.value = true
        void nextTick(() => directorDockRef.value?.focusInput())
      },
    })
    showNotice(summary, actions)
    scheduleStageViewport(() => {
      if (editor.doc.value.nodes.length <= 16) {
        fitStageAll()
      } else if (applied.created_shot_ids[0]) {
        handleLocateNode(applied.created_shot_ids[0])
      } else if (applied.updated_node_ids[0]) {
        handleLocateNode(applied.updated_node_ids[0])
      }
    })
  },
})

const completedDraftMap = computed<Record<string, boolean>>(() => {
  const map: Record<string, boolean> = {}
  const attempts = editor.board.value?.attempts ?? []
  for (const node of editor.doc.value.nodes) {
    if (node.kind !== 'video-draft') continue
    const takes = buildTakesForDraft(node, attempts)
    map[node.id] = takes.some(t => !t.unavailable && t.job?.status === 'completed')
  }
  return map
})

const batchQueueBlockedReasons = computed<Record<string, string>>(() => {
  const map: Record<string, string> = {}
  const currentBoard = editor.board.value
  const currentDoc = editor.doc.value
  for (const node of currentDoc.nodes) {
    if (node.kind !== 'video-draft') continue
    const incoming = findIncomingMediaEdges(currentDoc, node.id)
    const serverInput = currentBoard?.inputs?.[node.id]
    if (
      incoming.some(item => item.role === 'reference') ||
      Boolean(serverInput?.references?.length)
    ) {
      map[node.id] = '含参考图连线，视频工作台暂不支持自动带入，请断开参考图或复制提示词手动带图'
      continue
    }
    if (
      incoming.some(item => item.role === 'last_frame') ||
      Boolean(serverInput?.last_frame)
    ) {
      map[node.id] = '含尾帧多输入连线，请断开尾帧连线或在视频工作台手动上传尾帧'
      continue
    }
    if (serverInput && serverInput.available === false) {
      map[node.id] = '上游关联素材已失效或失去访问权限'
      continue
    }
    const lineage = resolveDraftLineage(currentDoc, node.id)
    if (lineage.mode === 'direct-image' && lineage.parentNode) {
      if (currentBoard?.assets[lineage.parentNode.id]?.available !== true) {
        map[node.id] = '关联原图已过期或失去访问权限'
        continue
      }
    } else if (lineage.originNode?.kind === 'video') {
      const asset = currentBoard?.assets[lineage.originNode.id]
      if (asset?.available !== true || asset.job?.status !== 'completed') {
        map[node.id] = '关联视频作品不可用或尚未完成'
      }
    }
  }
  return map
})

const batchQueueShots = computed<CanvasNodeDoc[]>(() => {
  const byId = new Map(editor.doc.value.nodes.map(n => [n.id, n]))
  if (batchQueueShotIds.value.length > 0) {
    return batchQueueShotIds.value
      .map(id => byId.get(id))
      .filter((n): n is CanvasNodeDoc => Boolean(n && n.kind === 'video-draft'))
  }
  return editor.doc.value.nodes.filter(n => n.kind === 'video-draft')
})

const pendingBatchQueueHeadNode = computed<CanvasNodeDoc | null>(() => {
  const headId = pendingBatchQueueIds.value[0]
  if (!headId) return null
  return editor.doc.value.nodes.find(n => n.id === headId && n.kind === 'video-draft') ?? null
})

function persistPendingBatchQueue(ids: string[], boardIdOverride?: string, userIdOverride?: number): void {
  const uid = userIdOverride ?? authStore.user?.id
  const bid = boardIdOverride ?? editor.board.value?.id
  if (!uid || !bid) return
  writeCanvasBatchQueue(uid, bid, ids)
  if (authStore.user?.id === uid && editor.board.value?.id === bid) {
    pendingBatchQueueIds.value = ids
  }
}

function restorePendingBatchQueue(): void {
  const uid = authStore.user?.id
  const bid = editor.board.value?.id
  if (!uid || !bid) {
    pendingBatchQueueIds.value = []
    return
  }
  pendingBatchQueueIds.value = readCanvasBatchQueue(uid, bid)
}

function clearPendingBatchQueue(): void {
  persistPendingBatchQueue([])
}

function toggleDirectorDock(): void {
  const nextOpen = !directorOpen.value
  if (nextOpen && !director.isRunning.value) {
    const hasNodes = editor.doc.value.nodes.length > 0
    const hasPendingDraft = Boolean(
      (director.blueprint.value && !director.lastCreated.value) ||
        (director.patchPlan.value && !director.lastPatchApplied.value) ||
        director.assistantText.value || director.breakdown.value,
    )
    if (!hasPendingDraft) {
      director.mode.value = hasNodes ? 'optimize' : 'storyboard'
    }
  }
  directorOpen.value = nextOpen
  if (directorOpen.value) {
    void nextTick(() => directorDockRef.value?.focusInput())
  }
}

function openDirectorForStoryboard(): void {
  director.mode.value = 'storyboard'
  directorOpen.value = true
  void nextTick(() => directorDockRef.value?.focusInput())
}

function handleInspectorAiPolish(nodeId: string, action: PolishActionId): void {
  const node = editor.doc.value.nodes.find(n => n.id === nodeId)
  if (!node || (node.kind !== 'note' && node.kind !== 'video-draft')) return
  selectedNodeId.value = node.id
  director.mode.value = 'assistant'
  directorOpen.value = true
  if (action === 'custom') {
    void nextTick(() => directorDockRef.value?.focusInput())
    return
  }
  void director.quickPolishNode(node, action)
}

function handleApplyDirectorPrompt(nodeId: string, text: string, mode: 'replace' | 'append'): void {
  const node = editor.doc.value.nodes.find(n => n.id === nodeId)
  if (!node) return
  const clean = text.trim()
  if (!clean) return
  const nextPrompt =
    mode === 'append' && node.prompt?.trim()
      ? `${node.prompt.trim()}\n${clean}`
      : clean
  editor.changeNode(nodeId, { prompt: nextPrompt })
  editor.commit()
  showNotice(mode === 'replace' ? '已替换节点提示词（⌘Z 可撤销）。' : '已追加到节点提示词（⌘Z 可撤销）。')
}

function handleCreateNoteFromText(text: string): void {
  const clean = text.trim()
  if (!clean) return
  const pos = stageRef.value?.getSuggestedPosition()
  const id = editor.addNote(pos)
  if (!id) return
  editor.changeNode(id, { title: 'AI 设定便签', prompt: clean })
  editor.commit()
  selectedNodeId.value = id
  void nextTick(() => handleLocateNode(id))
}

function handleCreateDraftFromText(text: string): void {
  const clean = text.trim()
  if (!clean) return
  const pos = stageRef.value?.getSuggestedPosition()
  const id = editor.addRootDraft(pos)
  if (!id) return
  editor.changeNode(id, { title: 'AI 分镜草稿', prompt: clean })
  editor.commit()
  selectedNodeId.value = id
  void nextTick(() => handleLocateNode(id))
}

function openBatchQueue(shotIds?: string[]): void {
  batchRenderStartError.value = ''
  batchQueueShotIds.value = Array.isArray(shotIds) && shotIds.length ? [...shotIds] : []
  batchQueueOpen.value = true
}

function closeBatchQueue(): void {
  batchQueueOpen.value = false
  batchRenderStartError.value = ''
}

async function refreshCharacters(created?: CharacterCardBundle) {
  const request = ++characterRequest
  charactersLoading.value = true
  try {
    const cards = await digitalAssetAPI.listCharacters({ limit: 100 })
    if (request !== characterRequest) return
    characterBundles.value = created && !cards.some(c => c.asset.id === created.asset.id) ? [created, ...cards] : cards
  } catch {
    if (request === characterRequest) characterBundles.value = created ? [created] : []
  } finally {
    if (request === characterRequest) charactersLoading.value = false
  }
}

function addSceneAnchor(scene: ScriptScene): boolean {
  const at = stageRef.value?.getSuggestedPosition(!isMobile.value)
  const id = editor.addNote(at, {
    title: scene.name, color: scene.color,
    prompt: [scene.time_of_day, scene.lighting, scene.environment_prompt].filter(Boolean).join('\n'),
  })
  if (!id) return false
  void editor.save()
  return true
}

function openBatchVoiceover(shotIds?: string[]): void {
  void refreshCharacters()
  batchVoiceoverShotIds.value = Array.isArray(shotIds) && shotIds.length ? [...shotIds] : []
  batchVoiceoverOpen.value = true
}

function closeBatchVoiceover(): void {
  batchVoiceoverOpen.value = false
}

function handleBatchVoiceoverGenerated(nodeId: string, asset: CanvasAudioAsset): void {
  editor.setVoiceoverAudio(nodeId, asset.id)
  void editor.save()
}

async function handleStartBatchRender(payload: BatchRenderStartInput): Promise<void> {
  if (batchRenderStarting.value) return
  batchRenderStarting.value = true
  batchRenderStartError.value = ''
  try {
    const res = await batchRender.start(payload)
    if (!res.ok) {
      batchRenderStartError.value = res.message
      return
    }
    batchQueueOpen.value = false
    clearPendingBatchQueue()
    showNotice(`已启动一键批量生成（共 ${res.startedCount} 镜），可在顶部查看实时进度。`)
  } finally {
    batchRenderStarting.value = false
  }
}

function batchItemStatusLabel(status: BatchRenderItemStatus, upstreamTitle?: string): string {
  switch (status) {
    case 'queued':
      return '排队中'
    case 'waiting_upstream':
      return `等待「${upstreamTitle || '上镜'}」`
    case 'preparing':
      return '准备素材'
    case 'binding':
      return '绑定草稿'
    case 'submitting':
      return '提交中'
    case 'running':
      return '生成中'
    case 'completed':
      return '已成片'
    case 'failed':
      return '失败'
    case 'uncertain':
      return '待核对'
    case 'skipped':
      return '已跳过'
  }
}

function batchItemToneClass(status: BatchRenderItemStatus): string {
  if (status === 'completed') return 'is-ok'
  if (status === 'failed' || status === 'uncertain' || status === 'skipped') return 'is-warn'
  return 'is-draft'
}

async function handleStartBatchQueue(orderedIds: string[]): Promise<void> {
  batchQueueOpen.value = false
  const ownerId = authStore.user?.id
  const targetBoardId = editor.board.value?.id
  if (!orderedIds.length || !ownerId || !targetBoardId) return
  // Keep head shot in queue until Video Studio confirms draft status === 'ready'.
  persistPendingBatchQueue(orderedIds, targetBoardId, ownerId)
  await handleOpenInVideoStudio(orderedIds[0])
}

async function advancePendingBatchQueue(): Promise<void> {
  const ownerId = authStore.user?.id
  const targetBoardId = editor.board.value?.id
  const headNode = pendingBatchQueueHeadNode.value
  if (!ownerId || !targetBoardId || !headNode) return
  persistPendingBatchQueue([...pendingBatchQueueIds.value], targetBoardId, ownerId)
  await handleOpenInVideoStudio(headNode.id)
}

function skipMissingBatchQueueHead(): void {
  const ownerId = authStore.user?.id
  const targetBoardId = editor.board.value?.id
  if (!ownerId || !targetBoardId || !pendingBatchQueueIds.value.length) return
  persistPendingBatchQueue(pendingBatchQueueIds.value.slice(1), targetBoardId, ownerId)
}

const hasInFlightVideoJobs = computed(() => hasInFlightBoardVideoJobs(editor.board.value))

const searchableNodes = computed<SearchableNodeEntry[]>(() => {
  const labels = buildBranchLabelMap(editor.doc.value, editor.board.value?.attempts ?? [])
  return editor.doc.value.nodes.map(node => ({
    id: node.id,
    kind: node.kind,
    title:
      node.title ||
      (node.kind === 'image'
        ? '图片原图'
        : node.kind === 'video'
          ? '视频作品'
          : node.kind === 'video-draft'
            ? '视频分镜草稿'
            : node.kind === 'group'
              ? '分镜分组'
              : '灵感便签'),
    subtitle: [labels.get(node.id), node.prompt?.slice(0, 36)].filter(Boolean).join(' · '),
  }))
})

const boardVideoJobs = computed(() => collectBoardVideoJobs(editor.board.value))
const deliveryJobs = computed(() =>
  previewedJob.value ? [previewedJob.value] : boardVideoJobs.value,
)

function routeBoardId(): string | undefined {
  const raw = route.query.board
  const val = Array.isArray(raw) ? raw[0] : raw
  return typeof val === 'string' && val.trim() ? val.trim() : undefined
}

function routeNodeId(): string | undefined {
  const raw = route.query.node
  const val = Array.isArray(raw) ? raw[0] : raw
  return typeof val === 'string' && isCanvasUuid(val.trim()) ? val.trim() : undefined
}

async function confirmDiscardIfDirty(
  message = '当前画布有未保存或未确认的修改，继续操作可能丢失这些更改。确定要继续吗？',
  title = '放弃未保存的修改？',
): Promise<boolean> {
  if (!editor.dirty.value && !editor.saving.value && !editor.saveUnconfirmed.value && !editor.conflict.value) return true
  return askConfirm({ title, message, confirmText: '继续', danger: false })
}

async function applyCanvasHandoffPrompt(promptText: string, customTitle?: string) {
  const cleanPrompt = promptText.trim()
  if (!cleanPrompt || editor.conflict.value || editor.busy.value) return false
  const handoffTitle = (customTitle || libraryHandoff.value?.title || '画廊同款分镜').trim()

  // When no board is open yet, create the board WITH the storyboard nodes already embedded so
  // route query synchronization (`?board=...`) loads the persisted nodes instead of an empty board.
  if (!editor.board.value) {
    const built = buildStoryboardDocumentFromPrompt({ title: handoffTitle, prompt: cleanPrompt })
    if (!built || !built.nodeIds.length) return false
    const initialDoc = sanitizeDocument({
      viewport: { x: 0, y: 0, zoom: 1 },
      nodes: built.nodes,
      edges: built.edges,
    })
    const created = await editor.create(handoffTitle || '画廊同款分镜', initialDoc)
    if (!created) return false
    const createdId = created.id
    pendingFitBoardId = createdId
    libraryAutoFilled.value = true
    canvasHandoffSummary.value =
      built.shotCount >= 2
        ? `已在画布中自动生成 ${built.shotCount} 个串联分镜草稿节点`
        : '已在画布中自动生成视频草稿节点'
    await router.replace({ path: '/creative-canvas', query: { board: createdId, node: built.nodeIds[0] } })
    handleSelectNode(built.nodeIds[0])
    await nextTick()
    fitStageAll()
    return true
  }

  const result = editor.addStoryboardFromPrompt({
    title: handoffTitle,
    prompt: cleanPrompt,
  })
  if (!result || !result.nodeIds.length) return false
  libraryAutoFilled.value = true
  canvasHandoffSummary.value =
    result.shotCount >= 2
      ? `已在画布中自动生成 ${result.shotCount} 个串联分镜草稿节点`
      : '已在画布中自动生成视频草稿节点'
  handleSelectNode(result.nodeIds[0])
  await nextTick()
  fitStageAll()
  void editor.save()
  return true
}

async function maybeAutoApplyCanvasHandoff() {
  if (canvasHandoffApplied || !libraryHandoff.value?.prompt?.trim()) return
  if (editor.busy.value || editor.conflict.value || editor.error.value) return
  canvasHandoffApplied = true
  const applied = await applyCanvasHandoffPrompt(libraryHandoff.value.prompt, libraryHandoff.value.title)
  if (!applied) {
    canvasHandoffApplied = false
  }
}

async function openAndRestoreSelection(boardId?: string, requestedNodeId?: string) {
  await editor.open(boardId)
  if (requestedNodeId && editor.doc.value.nodes.some(n => n.id === requestedNodeId)) {
    selectedNodeId.value = requestedNodeId
    if (!isMobile.value) {
      inspectorOpen.value = true
    }
  }
  if (pendingFitBoardId && editor.board.value?.id === pendingFitBoardId) {
    pendingFitBoardId = null
    await nextTick()
    fitStageAll()
  }
  await maybeAutoApplyCanvasHandoff()
}

watch(
  () => [authStore.user?.id, routeBoardId(), routeNodeId()] as const,
  ([userId, boardId, targetNode], previous) => {
    if (previous && previous[0] !== userId) {
      posterCache.value.dispose()
      thumbCache.value.dispose()
      posterCache.value = createVideoPosterCache()
      thumbCache.value = createCanvasImageThumbCache(userId)
      durations.clear()
      characterRequest++
      characterBundles.value = []
      charactersLoading.value = false
      batchVoiceoverOpen.value = false
      director.resetForOwnerChange()
      batchRender.resetForBoardOrOwnerChange()
      directorOpen.value = false
      batchQueueOpen.value = false
      pendingBatchQueueIds.value = []
    }
    if (!userId) return
    if (previous && previous[0] === userId && previous[1] === boardId && editor.board.value?.id === boardId) {
      if (targetNode && editor.doc.value.nodes.some(n => n.id === targetNode)) {
        handleLocateNode(targetNode)
      }
      return
    }
    selectedNodeId.value = null
    selectedEdgeId.value = null
    multiSelectedIds.value = []
    inspectorOpen.value = false
    compareParentId.value = null
    lightboxNodeId.value = null
    reelOpen.value = false
    batchQueueOpen.value = false
    keyframesOpen.value = false
    clearNotice()
    void openAndRestoreSelection(boardId, targetNode)
  },
  { immediate: true },
)

watch(
  () => editor.board.value?.id,
  nextBoardId => {
    tableViewMounted.value = viewMode.value === 'table'
    restorePendingBatchQueue()
    director.onBoardChanged(nextBoardId ?? null)
    batchRender.resetForBoardOrOwnerChange()
  },
)

watch(
  () => editor.boardSessionEpoch.value,
  (nextEpoch, prevEpoch) => {
    if (prevEpoch !== undefined && nextEpoch !== prevEpoch) {
      director.onBoardReloaded()
    }
  },
)

watch(
  () => editor.doc.value.nodes,
  nodes => {
    const idSet = new Set(nodes.map(n => n.id))
    if (selectedNodeId.value && !idSet.has(selectedNodeId.value)) {
      selectedNodeId.value = null
      inspectorOpen.value = false
    }
    if (multiSelectedIds.value.length) {
      const next = multiSelectedIds.value.filter(id => idSet.has(id))
      if (next.length !== multiSelectedIds.value.length) {
        multiSelectedIds.value = next
      }
    }
    if (compareParentId.value && !idSet.has(compareParentId.value)) {
      compareParentId.value = null
    }
    if (lightboxNodeId.value && !idSet.has(lightboxNodeId.value)) {
      lightboxNodeId.value = null
    }
  },
)

watch(
  () => editor.doc.value.edges,
  edges => {
    if (!selectedEdgeId.value) return
    const exists = edges.some(e => `${e.source}->${e.target}` === selectedEdgeId.value)
    if (!exists) {
      selectedEdgeId.value = null
    }
  },
)

const POLL_INTERVAL_MS = 4000
let pollTimer: ReturnType<typeof setInterval> | null = null

function stopVideoJobPolling() {
  if (pollTimer !== null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function syncVideoJobPolling(immediateCheck = false) {
  const hidden = typeof document !== 'undefined' && document.visibilityState === 'hidden'
  if (!editor.board.value || !hasInFlightVideoJobs.value || hidden) {
    stopVideoJobPolling()
    return
  }
  if (immediateCheck) {
    void editor.refreshBoardSilently()
  }
  if (pollTimer === null) {
    pollTimer = setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        stopVideoJobPolling()
        return
      }
      if (!editor.board.value || !hasInFlightVideoJobs.value) {
        stopVideoJobPolling()
        return
      }
      void editor.refreshBoardSilently()
    }, POLL_INTERVAL_MS)
  }
}

async function prepareDigitalHumanBind(): Promise<{ readonly boardId: string; readonly revision: number } | null> {
  if (!editor.board.value || editor.conflict.value) return null
  if (editor.dirty.value || editor.saving.value || editor.saveUnconfirmed.value) {
    const ok = await editor.save()
    if (!ok || editor.conflict.value) return null
  }
  const latest = editor.board.value
  if (!latest) return null
  return { boardId: latest.id, revision: latest.revision }
}

function handleDigitalHumanSubmitted(_job: VideoJob) {
  void editor.refreshBoardSilently()
  syncVideoJobPolling(false)
}

function onDocumentVisibilityChange() {
  if (typeof document === 'undefined') return
  if (document.visibilityState === 'hidden') {
    stopVideoJobPolling()
  } else {
    syncVideoJobPolling(true)
  }
}

watch(
  () => [editor.board.value?.id ?? null, hasInFlightVideoJobs.value] as const,
  ([boardId, inFlight], previous) => {
    if (previous && previous[0] !== boardId) {
      stopVideoJobPolling()
    }
    if (boardId && inFlight) {
      syncVideoJobPolling(false)
    } else {
      stopVideoJobPolling()
    }
  },
  { immediate: true },
)

function closeInspector() {
  inspectorOpen.value = false
  const target = inspectorOpener
  inspectorOpener = null
  if (target?.isConnected) {
    void nextTick(() => target.focus())
  }
}

function openInspectorForSelected() {
  inspectorOpen.value = true
  if (viewMode.value === 'canvas' && selectedNodeId.value) {
    void stageRef.value?.ensureNodeVisible(selectedNodeId.value, { avoidInspector: !isMobile.value })
  }
}

function handleSelectNode(id: string | null) {
  selectedNodeId.value = id
  if (id) {
    selectedEdgeId.value = null
  }
  if (!id) {
    inspectorOpen.value = false
    return
  }
  if (!isMobile.value) {
    inspectorOpen.value = true
  }
  void stageRef.value?.ensureNodeVisible(id, { avoidInspector: !isMobile.value && inspectorOpen.value })
}

function handleSelectEdge(edgeId: string | null) {
  selectedEdgeId.value = edgeId
  if (edgeId) {
    selectedNodeId.value = null
    multiSelectedIds.value = []
    inspectorOpen.value = false
  }
}

function handleSelectionChange(nodeIds: string[]) {
  multiSelectedIds.value = [...nodeIds]
  if (nodeIds.length > 0) {
    selectedEdgeId.value = null
  }
}

function handleInspectDraft(draftId: string, trigger?: HTMLElement) {
  if (viewMode.value === 'table') multiSelectedIds.value = []
  inspectorOpener = trigger ?? null
  selectedNodeId.value = draftId
  selectedEdgeId.value = null
  inspectorOpen.value = true
  if (viewMode.value === 'canvas') void stageRef.value?.ensureNodeVisible(draftId, { avoidInspector: !isMobile.value })
}

function handleLocateNode(nodeId: string) {
  if (!editor.doc.value.nodes.some(n => n.id === nodeId)) return
  const fromTable = viewMode.value === 'table'
  if (fromTable) {
    viewMode.value = 'canvas'
    multiSelectedIds.value = []
  }
  selectedNodeId.value = nodeId
  selectedEdgeId.value = null
  if (!isMobile.value) {
    inspectorOpen.value = true
  }
  const focus = () => void stageRef.value?.focusNode(nodeId, !isMobile.value)
  if (fromTable) scheduleStageViewport(focus)
  else focus()
}

async function handleSelectBoard(nextId: string) {
  const currentId = editor.board.value?.id || ''
  if (nextId === currentId) return
  if (!(await confirmDiscardIfDirty())) return
  const query = { ...route.query }
  if (nextId) {
    query.board = nextId
  } else {
    delete query.board
  }
  await router.replace({ query })
}

async function handleDuplicateBoard(sourceId: string) {
  if (!(await confirmDiscardIfDirty())) return
  const duplicated = await editor.duplicateBoard(sourceId)
  if (!duplicated) return
  switcherModalOpen.value = false
  await router.replace({ query: { ...route.query, board: duplicated.id } })
}

function buildTemplateDocument(templateId: Exclude<CanvasTemplateId, 'blank'>): CanvasDocument {
  const base = emptyCanvasDocument()
  if (templateId === 'three-angles') {
    const nodes: CanvasNodeDoc[] = [
      {
        id: createCanvasUuid(),
        kind: 'group',
        x: 40,
        y: 40,
        width: 1380,
        height: 520,
        color: 'teal',
        title: '一图三运镜对比',
      },
      {
        id: createCanvasUuid(),
        kind: 'note',
        x: 72,
        y: 112,
        width: 296,
        height: 248,
        color: 'amber',
        title: '使用指引',
        prompt:
          '1. 点击顶部或右键「导入原图」，将同一张底图放入左侧区域\n2. 从原图右侧端口分别拖线连接到右侧 3 个运镜草稿\n3. 出片后点击「对比分支」即可并排对照运镜效果',
      },
      {
        id: createCanvasUuid(),
        kind: 'video-draft',
        x: 424,
        y: 112,
        title: '运镜 A · 缓慢推镜',
        prompt: '镜头缓慢平稳向前推进，主体保持画面中央，景深逐渐变浅，电影级光影质感。',
      },
      {
        id: createCanvasUuid(),
        kind: 'video-draft',
        x: 756,
        y: 112,
        title: '运镜 B · 环绕跟拍',
        prompt: '镜头围绕主体平滑半圆环绕移动，背景产生自然视差，光线随视角柔和变化。',
      },
      {
        id: createCanvasUuid(),
        kind: 'video-draft',
        x: 1088,
        y: 112,
        title: '运镜 C · 升格拉远',
        prompt: '镜头平稳缓缓拉远并微微抬升，展现完整环境与空间纵深，氛围克制舒缓。',
      },
    ]
    return sanitizeDocument({
      viewport: base.viewport,
      nodes,
      edges: [],
    })
  }

  const shot1Id = createCanvasUuid()
  const shot2Id = createCanvasUuid()
  const shot3Id = createCanvasUuid()
  const nodes: CanvasNodeDoc[] = [
    {
      id: createCanvasUuid(),
      kind: 'group',
      x: 40,
      y: 40,
      width: 1180,
      height: 740,
      color: 'blue',
      title: '三镜分镜规划',
    },
    {
      id: createCanvasUuid(),
      kind: 'note',
      x: 72,
      y: 104,
      width: 460,
      height: 152,
      color: 'amber',
      title: '短片制作步骤',
      prompt:
        '1. 先完善「镜 1」描述并前往视频工作台出片\n2. 镜 1 完成后，点其右侧 + 号即可用成片尾帧续接下一镜（也可以独立完成 3 镜后再整理）\n3. 形成 2 镜及以上续镜链后，顶栏会自动出现「串片连播」入口',
    },
    {
      id: shot1Id,
      kind: 'video-draft',
      x: 72,
      y: 292,
      title: '镜 1 · 起镜（建立环境）',
      prompt: '广角建立镜头，交代主场景与时间氛围，镜头缓慢平稳横移入场，节奏从容。',
    },
    {
      id: shot2Id,
      kind: 'video-draft',
      x: 460,
      y: 292,
      title: '镜 2 · 承镜（主体推进）',
      prompt: '平稳推进至中近景，聚焦主体动作与情绪细节，光线自然过渡。',
    },
    {
      id: shot3Id,
      kind: 'video-draft',
      x: 848,
      y: 292,
      title: '镜 3 · 收镜（留白收束）',
      prompt: '镜头由主体缓缓拉远并留白定格，画面干净完整，情绪自然收束。',
    },
  ]
  return sanitizeDocument({
    viewport: base.viewport,
    nodes,
    edges: [],
  })
}

async function handleCreateBoard(title: string, templateId: CanvasTemplateId = 'blank') {
  if (!(await confirmDiscardIfDirty())) return
  createModalOpen.value = false
  const initialDoc = templateId !== 'blank' ? buildTemplateDocument(templateId) : undefined
  const created = await editor.create(title, initialDoc)
  if (!created) return
  const createdId = editor.board.value?.id || created.id
  if (templateId !== 'blank') {
    pendingFitBoardId = createdId
  }
  if (createdId && routeBoardId() !== createdId) {
    await router.replace({ query: { ...route.query, board: createdId } })
  } else if (templateId !== 'blank') {
    pendingFitBoardId = null
    await nextTick()
    fitStageAll()
  }
}

async function handleSave() {
  await editor.save()
}

async function handleReloadBoard() {
  if (!(await confirmDiscardIfDirty('重新加载将覆盖当前未保存修改，确定继续吗？', '重新加载最新画布？'))) return
  posterRevision.value += 1
  await editor.open(routeBoardId())
}

async function handleRetry() {
  if (editor.board.value && (editor.dirty.value || editor.saveUnconfirmed.value) && !editor.conflict.value) {
    await editor.save()
    return
  }
  posterRevision.value += 1
  await editor.open(routeBoardId())
}

async function handleDeleteBoard() {
  if (!editor.board.value) return
  const ok = await askConfirm({
    title: '删除当前画布',
    message: `确定删除画布「${editor.title.value || '未命名画布'}」吗？画布中的生图与视频原作品不会被删除。`,
    confirmText: '确认删除',
    danger: true,
  })
  if (!ok) return
  const removed = await editor.removeBoard()
  if (removed) {
    const query = { ...route.query }
    delete query.board
    await router.replace({ query })
  }
}

async function handleImportImage(payload: { original: StudioOriginal; title: string }) {
  const at = stageRef.value?.getSuggestedPosition(!isMobile.value)
  const id = editor.addImageNode(payload.original, payload.title, at)
  if (!id) return
  handleSelectNode(id)
  await editor.save()
}

async function handleImportVideo(payload: { videoId: string; title: string }) {
  const at = stageRef.value?.getSuggestedPosition(!isMobile.value)
  const id = editor.addVideoNode(payload.videoId, payload.title, at)
  if (!id) return
  handleSelectNode(id)
  await editor.save()
}

async function handleImportCharacter(bundle: import('@/types/digitalAsset').CharacterCardBundle) {
  const at = stageRef.value?.getSuggestedPosition(!isMobile.value)
  const id = editor.addCharacterAnchorNote(bundle, at)
  if (!id) return
  handleSelectNode(id)
  await editor.save()
}

function handleAddNote() {
  const at = stageRef.value?.getSuggestedPosition(!isMobile.value)
  const id = editor.addNote(at)
  if (id) handleSelectNode(id)
}

function handleOpenLibrary() {
  void router.push('/library/ads')
}

function handleAddNoteAt(at: { x: number; y: number }) {
  const id = editor.addNote(at)
  if (id) handleSelectNode(id)
}

function handleAddGroup() {
  const at = stageRef.value?.getSuggestedPosition(!isMobile.value)
  const id = editor.addGroup(at)
  if (id) handleSelectNode(id)
}

function handleAddGroupAt(at: { x: number; y: number }) {
  const id = editor.addGroup(at)
  if (id) handleSelectNode(id)
}

function handleAddRootDraft() {
  const at = stageRef.value?.getSuggestedPosition(!isMobile.value)
  const id = editor.addRootDraft(at)
  if (id) handleSelectNode(id)
}

function handleAddRootDraftAt(at: { x: number; y: number }) {
  const id = editor.addRootDraft(at)
  if (id) handleSelectNode(id)
}

function handleAutoLayout() {
  const changed = editor.autoLayout()
  if (changed) {
    void nextTick(() => fitStageAll())
  }
}

function handleOpenReel() {
  if (!storyboardShots.value.length) return
  reelOpen.value = true
}

function handlePreviewImage(nodeId: string) {
  const target = editor.doc.value.nodes.find(n => n.id === nodeId && n.kind === 'image')
  if (!target) return
  lightboxNodeId.value = nodeId
}

function handleCreateDraft(sourceNodeId: string) {
  const id = editor.newDraft(sourceNodeId)
  if (id) handleSelectNode(id)
}

function handleNewDraftAt(sourceNodeId: string, at: { x: number; y: number }) {
  const id = editor.newDraft(sourceNodeId, at)
  if (id) handleSelectNode(id)
}

function handleCreateDraftFromTopbar() {
  if (!activeBranchSourceId.value) return
  handleCreateDraft(activeBranchSourceId.value)
}

function openCompareModal(parentNodeId: string) {
  compareParentId.value = parentNodeId
}

function handleCompareFromTopbar() {
  if (!compareTargetNodeId.value) return
  openCompareModal(compareTargetNodeId.value)
}

function handleUpdateTitle(nodeId: string, title: string) {
  editor.changeNode(nodeId, { title })
}

function handleUpdatePrompt(nodeId: string, prompt: string) {
  editor.changeNode(nodeId, { prompt })
}

function handleUpdateCharacters(nodeId: string, characters: import('@/features/creative-canvas/types').CanvasCharacterRef[]) {
  if (editor.updateNodeCharacters(nodeId, characters)) {
    void editor.save()
  }
}

function handleUpdateNarration(nodeId: string, narration: string) {
  editor.changeNode(nodeId, { narration })
}

function handleSetVoiceoverAudio(nodeId: string, audioId: string | null) {
  if (editor.setVoiceoverAudio(nodeId, audioId)) {
    void editor.save()
  }
}

function handleUpdateStyle(
  nodeId: string,
  patch: { color?: CanvasNodeColor | ''; width?: number; height?: number },
  shouldCommit: boolean,
) {
  editor.updateNodeStyle(nodeId, patch, shouldCommit)
}

function handleDuplicateNodes(ids: string[]) {
  if (!ids.length) return
  const created = editor.duplicateNodes(ids)
  if (!created.length) return
  selectedEdgeId.value = null
  multiSelectedIds.value = created
  handleSelectNode(created[created.length - 1]!)
}

type AlignNodesMode =
  | 'left'
  | 'center-x'
  | 'top'
  | 'center-y'
  | 'distribute-x'
  | 'distribute-y'
  | 'distribute-h'
  | 'distribute-v'

function handleAlignNodes(ids: string[], mode: AlignNodesMode) {
  if (ids.length < 2) return
  if (mode === 'left' || mode === 'top') {
    editor.alignNodes(ids, mode)
    return
  }
  if (mode === 'distribute-x' || mode === 'distribute-h') {
    editor.alignNodes(ids, 'distribute-h')
    return
  }
  if (mode === 'distribute-y' || mode === 'distribute-v') {
    editor.alignNodes(ids, 'distribute-v')
    return
  }
  const idSet = new Set(ids)
  const targets = editor.doc.value.nodes.filter(n => idSet.has(n.id))
  if (targets.length < 2) return
  if (mode === 'center-x') {
    const minX = Math.min(...targets.map(n => n.x))
    const maxX = Math.max(...targets.map(n => n.x + getNodeDimensions(n).width))
    const midX = (minX + maxX) / 2
    editor.moveNodes(
      targets.map(n => ({
        id: n.id,
        x: Math.round(midX - getNodeDimensions(n).width / 2),
        y: n.y,
      })),
    )
    return
  }
  if (mode === 'center-y') {
    const minY = Math.min(...targets.map(n => n.y))
    const maxY = Math.max(...targets.map(n => n.y + getNodeDimensions(n).height))
    const midY = (minY + maxY) / 2
    editor.moveNodes(
      targets.map(n => ({
        id: n.id,
        x: n.x,
        y: Math.round(midY - getNodeDimensions(n).height / 2),
      })),
    )
  }
}

function handleRemoveEdge(sourceId: string, targetId: string) {
  const result = editor.removeEdge(sourceId, targetId)
  if (!result.ok) {
    showNotice(result.reason || '该连线当前不可断开。')
    return
  }
  if (selectedEdgeId.value === `${sourceId}->${targetId}`) {
    selectedEdgeId.value = null
  }
}

function handleRemoveNode(nodeId: string) {
  const result = editor.removeNode(nodeId)
  if (!result.ok) {
    if (result.reason) showNotice(result.reason)
    return
  }
  if (selectedNodeId.value === nodeId) {
    selectedNodeId.value = null
    inspectorOpen.value = false
  }
  if (lightboxNodeId.value === nodeId) {
    lightboxNodeId.value = null
  }
  if (multiSelectedIds.value.includes(nodeId)) {
    multiSelectedIds.value = multiSelectedIds.value.filter(id => id !== nodeId)
  }
}

async function handleRemoveNodes(ids: string[]) {
  const uniqueIds = Array.from(new Set(ids))
  if (!uniqueIds.length) return
  if (uniqueIds.length === 1) {
    handleRemoveNode(uniqueIds[0]!)
    return
  }
  const attempts = editor.board.value?.attempts ?? []
  const lockCheck = canRemoveNodes(editor.doc.value, uniqueIds, attempts)
  if (!lockCheck.ok) {
    showNotice(lockCheck.reason || '所选节点包含已被已提交分镜依赖的上游素材，暂不可单独移除。')
    return
  }
  const idSet = new Set(uniqueIds)
  const targets = editor.doc.value.nodes.filter(n => idSet.has(n.id))
  if (!targets.length) return
  const hasProtectedNode = targets.some(node => {
    if (node.kind === 'image' || node.kind === 'video') return true
    if (node.kind === 'video-draft') {
      return attempts.some(a => a.node_id === node.id)
    }
    return false
  })
  if (hasProtectedNode) {
    const ok = await askConfirm({
      title: `移除选中的 ${targets.length} 个节点？`,
      message: '所选节点包含图片/视频素材或已有生成记录的分镜。此操作仅从画布移除引用，不会删除原作品或取消任务。',
      confirmText: '确认移除',
      danger: true,
    })
    if (!ok) return
  }
  const result = editor.removeNodes(uniqueIds)
  if (!result.ok) {
    if (result.reason) showNotice(result.reason)
    return
  }
  if (selectedNodeId.value && idSet.has(selectedNodeId.value)) {
    selectedNodeId.value = null
    inspectorOpen.value = false
  }
  if (lightboxNodeId.value && idSet.has(lightboxNodeId.value)) {
    lightboxNodeId.value = null
  }
  multiSelectedIds.value = multiSelectedIds.value.filter(id => !idSet.has(id))
}

async function handleOpenInVideoStudio(draftNodeId: string): Promise<boolean> {
  compareParentId.value = null
  return await editor.toStudio(draftNodeId)
}

function handlePreviewJob(job: VideoJob, trigger: HTMLElement, nodeId?: string) {
  previewedJob.value = job
  if (nodeId) {
    selectedNodeId.value = nodeId
    const node = editor.doc.value.nodes.find(n => n.id === nodeId)
    if (node?.kind === 'video-draft') {
      const takes = buildTakesForDraft(node, editor.board.value?.attempts ?? [])
      const matched = takes.find(item => item.requestId === job.id)
      const prov = describeDraftProvenance(editor.doc.value, node.id, editor.board.value?.attempts ?? [])
      deliveryCanvasContext.value = {
        nodeTitle: node.title || '视频分镜',
        takeLabel: matched ? `v${matched.takeNumber}${matched.isPinned ? ' · 已固定展示' : ' · 当前选中'}` : '分镜成片',
        prompt: node.prompt || '',
        provenance: prov.detail,
      }
    } else if (node?.kind === 'video') {
      deliveryCanvasContext.value = {
        nodeTitle: node.title || '导入视频作品',
        takeLabel: '画布导入作品',
        provenance: '已授权的工作台成片引用，可在画布就地审片或用尾帧续接下一镜',
      }
    } else {
      deliveryCanvasContext.value = null
    }
  } else {
    deliveryCanvasContext.value = null
  }
  void deliveryRef.value?.open(job, 'details', trigger)
}

function handleJobExpired(jobId: string) {
  posterCache.value.invalidate(jobId)
}

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  const tag = target.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target.isContentEditable
}

function onKeydown(event: KeyboardEvent) {
  if (quick.value || keyframesOpen.value) return
  if (typeof document !== 'undefined' && document.querySelector('dialog.vs-delivery-dialog[open]')) {
    return
  }
  if (event.key === 'Escape' && !event.defaultPrevented) {
    if (topbarRef.value?.closeMenus()) {
      event.preventDefault()
      return
    }
    if (createModalOpen.value) {
      event.preventDefault()
      createModalOpen.value = false
      return
    }
    if (lightboxNodeId.value) {
      event.preventDefault()
      lightboxNodeId.value = null
      return
    }
    if (reelOpen.value) {
      event.preventDefault()
      reelOpen.value = false
      return
    }
    if (batchQueueOpen.value) {
      event.preventDefault()
      batchQueueOpen.value = false
      return
    }
    if (directorOpen.value) {
      event.preventDefault()
      directorOpen.value = false
      return
    }
    if (compareParentId.value) {
      event.preventDefault()
      compareParentId.value = null
      return
    }
    if (inspectorOpen.value) {
      event.preventDefault()
      closeInspector()
      return
    }
    if (focusMode.value) {
      event.preventDefault()
      focusMode.value = false
      return
    }
  }
  if (!editor.board.value) return
  if (
    compareParentId.value ||
    createModalOpen.value ||
    switcherModalOpen.value ||
    importModalOpen.value ||
    confirmState.value.open ||
    lightboxNodeId.value ||
    reelOpen.value ||
    batchQueueOpen.value
  ) {
    return
  }
  const mod = event.metaKey || event.ctrlKey
  const key = event.key.toLowerCase()
  if (mod && key === 's') {
    event.preventDefault()
    if ((editor.dirty.value || editor.saving.value || editor.saveUnconfirmed.value) && !editor.busy.value && !editor.conflict.value) {
      void handleSave()
    }
    return
  }
  if ((mod && key === 'f') || (!mod && event.key === '/' && !isEditableTarget(event.target))) {
    event.preventDefault()
    topbarRef.value?.focusSearch()
    return
  }
  if (isEditableTarget(event.target)) return
  if (mod && key === 'd') {
    event.preventDefault()
    const targetIds = multiSelectedIds.value.length > 0
      ? multiSelectedIds.value
      : selectedNodeId.value
        ? [selectedNodeId.value]
        : []
    if (targetIds.length > 0) {
      handleDuplicateNodes(targetIds)
    }
    return
  }
  if (!mod && key === 'b' && activeBranchSourceId.value) {
    event.preventDefault()
    handleCreateDraft(activeBranchSourceId.value)
    return
  }
  if (mod && key === 'z' && !event.shiftKey) {
    event.preventDefault()
    if (editor.canUndo.value) editor.undo()
    return
  }
  if ((mod && key === 'z' && event.shiftKey) || (mod && key === 'y')) {
    event.preventDefault()
    if (editor.canRedo.value) editor.redo()
    return
  }
  if (event.key === 'Delete' || event.key === 'Backspace') {
    if (selectedEdgeId.value) {
      event.preventDefault()
      const [sourceId, targetId] = selectedEdgeId.value.split('->')
      if (sourceId && targetId) {
        handleRemoveEdge(sourceId, targetId)
      }
      selectedEdgeId.value = null
      return
    }
    if (multiSelectedIds.value.length > 1) {
      event.preventDefault()
      void handleRemoveNodes([...multiSelectedIds.value])
      return
    }
    if (selectedNodeId.value) {
      event.preventDefault()
      handleRemoveNode(selectedNodeId.value)
    }
  }
}

function onResize() {
  const nextMobile = window.innerWidth <= 768
  if (nextMobile && !isMobile.value) {
    inspectorOpen.value = false
  }
  isMobile.value = nextMobile
}

function onBeforeUnload(event: BeforeUnloadEvent) {
  if (!editor.dirty.value && !editor.saving.value && !editor.saveUnconfirmed.value && !editor.conflict.value) return
  event.preventDefault()
  event.returnValue = ''
}

onBeforeRouteLeave(async () => await confirmDiscardIfDirty())

onMounted(() => {
  libraryHandoff.value = consumeLibraryWorkbenchHandoff()
  void maybeAutoApplyCanvasHandoff()
  window.addEventListener('keydown', onKeydown)
  window.addEventListener('resize', onResize)
  window.addEventListener('beforeunload', onBeforeUnload)
  document.addEventListener('visibilitychange', onDocumentVisibilityChange)
})

onBeforeUnmount(() => {
  stopVideoJobPolling()
  clearNotice()
  window.removeEventListener('keydown', onKeydown)
  window.removeEventListener('resize', onResize)
  window.removeEventListener('beforeunload', onBeforeUnload)
  document.removeEventListener('visibilitychange', onDocumentVisibilityChange)
  posterCache.value.dispose()
  thumbCache.value.dispose()
  durations.clear()
})
</script>
