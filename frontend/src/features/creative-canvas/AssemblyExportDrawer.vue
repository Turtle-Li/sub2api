<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="cc-modal-backdrop cc-export-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="轻合成与成片导出"
      @click.self="closeDrawer"
    >
      <aside class="cc-export-drawer">
        <header class="cc-export-head">
          <div>
            <h3>轻合成与导出</h3>
            <p class="cc-vo-modal-sub">
              串片、配乐、自动字幕、Logo 角标一站合成；成片渲染由独立 FFmpeg 节点异步完成，不消耗 AI 生成额度。
            </p>
          </div>
          <div class="cc-export-head-right">
            <button
              v-if="clips.length > 0"
              type="button"
              class="cc-btn is-sm"
              title="按续镜顺序连续预览原片"
              @click="emit('openReel')"
            >
              原片连播
            </button>
            <span class="cc-pill" :class="capabilities?.enabled ? 'is-ready' : 'is-warn'">
              {{
                capabilities?.enabled
                  ? capabilities.renderer_mode === 'remote'
                    ? '独立渲染节点就绪'
                    : '本地沙箱就绪'
                  : '待开启导出开关'
              }}
            </span>
            <button type="button" class="cc-btn is-sm" @click="closeDrawer">关闭</button>
          </div>
        </header>

        <nav class="cc-export-tabs" role="tablist" aria-label="轻合成配置分组">
          <button
            v-for="tab in TABS"
            :key="tab.id"
            type="button"
            role="tab"
            class="cc-export-tab"
            :class="{ 'is-active': activeTab === tab.id }"
            :aria-selected="activeTab === tab.id"
            @click="activeTab = tab.id"
          >
            {{ tab.label }}
            <span v-if="tab.badge" class="cc-boards-count">{{ tab.badge }}</span>
          </button>
        </nav>

        <div class="cc-export-body">
          <div v-if="loadError" class="cc-hint-box is-warn" role="alert">{{ loadError }}</div>
          <div v-if="directorRecipeApplied" class="cc-hint-box cc-export-director-banner" role="status">
            <span>已自动承接 <b>AI 导演整片配方</b>（画幅 / 配乐 / 字幕风格 / 片尾卡），可随时按需微调。</span>
          </div>

          <!-- TAB 1: Clips & Canvas Format -->
          <section v-if="activeTab === 'clips'" class="cc-export-pane">
            <div class="cc-export-format-grid">
              <label class="cc-vo-field">
                <span>输出画幅</span>
                <select v-model="aspectRatio" class="cc-vo-select">
                  <option value="16:9">16:9 横屏电影</option>
                  <option value="9:16">9:16 竖屏短视频</option>
                  <option value="1:1">1:1 方形社媒</option>
                </select>
              </label>
              <label class="cc-vo-field">
                <span>分辨率</span>
                <select v-model="resolution" class="cc-vo-select">
                  <option value="720p">720p 高清（推荐 · 速度快）</option>
                  <option value="1080p">1080p 全高清</option>
                </select>
              </label>
              <label class="cc-vo-field">
                <span>画面适配</span>
                <select v-model="fitMode" class="cc-vo-select">
                  <option value="cover">自动居中填满裁切</option>
                  <option value="contain">保留完整画面（黑边）</option>
                </select>
              </label>
            </div>

            <div v-if="clips.length === 0" class="cc-hint-box">
              当前画布还没有已完成的视频成片镜头。请先在画布中「一键批量生成」或单镜生成视频后再来合成导出。
            </div>

            <ul v-else class="cc-export-list">
              <li v-for="(clip, idx) in clips" :key="clip.key" class="cc-export-card">
                <div class="cc-export-card-top">
                  <label class="cc-vo-shot-check">
                    <input v-model="clip.enabled" type="checkbox" />
                    <strong>{{ idx + 1 }}. {{ clip.title }}</strong>
                  </label>
                  <div class="cc-export-card-actions">
                    <span class="cc-vo-meta">{{ formatAudioDuration(clip.durationMs) || '约 5s' }}</span>
                    <button
                      v-if="clip.enabled"
                      type="button"
                      class="cc-btn is-sm cc-bgm-climax-shot-btn"
                      :class="{ 'is-active': effectiveClimaxShotIndex === idx }"
                      :title="effectiveClimaxShotIndex === idx ? '当前为高潮对齐目标镜头' : '设为 BGM 高潮点对齐镜头'"
                      @click="climaxShotIndex = idx"
                    >
                      🔥 {{ effectiveClimaxShotIndex === idx ? '高潮镜' : '设高潮' }}
                    </button>
                    <span v-if="clip.voiceoverAudioId" class="cc-pill is-ready">已挂载 TTS</span>
                    <button type="button" class="cc-btn is-sm" :disabled="idx === 0" @click="moveClip(idx, -1)">上移</button>
                    <button type="button" class="cc-btn is-sm" :disabled="idx === clips.length - 1" @click="moveClip(idx, 1)">下移</button>
                  </div>
                </div>

                <div class="cc-export-clip-controls">
                  <label class="cc-vo-field">
                    <span>原声音量 {{ Math.round(clip.videoVolume * 100) }}%</span>
                    <input
                      v-model.number="clip.videoVolume"
                      type="range"
                      min="0"
                      max="1"
                      step="0.05"
                      @input="userTouchedVideoAudio = true"
                    />
                  </label>
                  <label class="cc-vo-field">
                    <span>起始裁切 (秒)</span>
                    <input v-model.number="clip.trimStartSec" type="number" min="0" step="0.1" class="cc-vo-select" />
                  </label>
                  <label class="cc-vo-field">
                    <span>结束裁切 (0=不裁)</span>
                    <input v-model.number="clip.trimEndSec" type="number" min="0" step="0.1" class="cc-vo-select" />
                  </label>
                  <label v-if="idx > 0" class="cc-vo-field">
                    <span>衔接转场</span>
                    <select v-model="clip.transition" class="cc-vo-select">
                      <option value="none">硬切</option>
                      <option value="fade">0.4s 叠化</option>
                    </select>
                  </label>
                </div>
              </li>
            </ul>
          </section>

          <!-- TAB 2: BGM (Preset Library / Local Upload / Reserved AI BGM) -->
          <section v-else-if="activeTab === 'bgm'" class="cc-export-pane">
            <div class="cc-export-subtabs" role="tablist">
              <button
                type="button"
                class="cc-dir-seg"
                :class="{ 'is-active': bgmSourceTab === 'preset' }"
                @click="bgmSourceTab = 'preset'"
              >
                情绪曲库
              </button>
              <button
                type="button"
                class="cc-dir-seg"
                :class="{ 'is-active': bgmSourceTab === 'upload' }"
                @click="bgmSourceTab = 'upload'"
              >
                本地上传
              </button>
              <button
                type="button"
                class="cc-dir-seg"
                :class="{ 'is-active': bgmSourceTab === 'ai' }"
                @click="bgmSourceTab = 'ai'"
              >
                AI 生成 BGM
                <span v-if="aiBgmEnabled" class="cc-bgm-tab-dot">Suno</span>
                <span v-else>(预留)</span>
              </button>
              <button
                v-if="bgmPresetId || bgmAudioId"
                type="button"
                class="cc-btn is-sm"
                style="margin-left: auto"
                @click="clearBgm"
              >
                不使用 BGM
              </button>
            </div>

            <div v-if="bgmSourceTab === 'preset'" class="cc-export-list">
              <div
                v-for="track in presetTracks"
                :key="track.id"
                class="cc-export-track-row"
                :class="{ 'is-selected': bgmPresetId === track.id && !bgmAudioId }"
              >
                <div>
                  <strong>{{ track.title }}</strong>
                  <span class="cc-vo-meta" style="margin-left: 8px">{{ track.mood }} · {{ formatAudioDuration(track.duration_ms) }}</span>
                </div>
                <div class="cc-export-card-actions">
                  <button type="button" class="cc-btn is-sm" @click="previewPresetTrack(track.id)">
                    {{ playingBgmKey === `preset:${track.id}` ? '停止' : '试听' }}
                  </button>
                  <button
                    type="button"
                    class="cc-btn is-sm"
                    :class="{ 'is-primary': bgmPresetId === track.id && !bgmAudioId }"
                    @click="selectPresetBgm(track.id)"
                  >
                    {{ bgmPresetId === track.id && !bgmAudioId ? '已选用' : '选用' }}
                  </button>
                </div>
              </div>
            </div>

            <div v-else-if="bgmSourceTab === 'upload'" class="cc-export-pane">
              <div class="cc-export-upload-bar">
                <input
                  ref="bgmFileInputRef"
                  type="file"
                  accept="audio/mpeg,audio/wav,audio/mp4,audio/ogg,audio/flac,.mp3,.wav,.m4a,.ogg"
                  class="sr-only"
                  @change="onUploadBgmFile"
                />
                <button
                  type="button"
                  class="cc-btn is-primary is-sm"
                  :disabled="uploadingBgm"
                  @click="bgmFileInputRef?.click()"
                >
                  {{ uploadingBgm ? '上传中…' : '+ 上传本地 BGM（MP3 / WAV / M4A，≤ 20MB）' }}
                </button>
                <span v-if="bgmUploadError" class="cc-vo-err">{{ bgmUploadError }}</span>
              </div>

              <div v-if="uploadedBgms.length === 0" class="cc-hint-box">
                尚未上传个人 BGM，上传后可跨画布复选并自动分析能量波形。
              </div>
              <div v-else class="cc-export-list">
                <div
                  v-for="asset in uploadedBgms"
                  :key="asset.id"
                  class="cc-export-track-row"
                  :class="{ 'is-selected': bgmAudioId === asset.id }"
                >
                  <div>
                    <strong>{{ asset.title }}</strong>
                    <span class="cc-vo-meta" style="margin-left: 8px">
                      {{ formatAudioDuration(asset.duration_ms) }} · {{ formatByteSize(asset.byte_size) }}
                      <template v-if="asset.metadata?.climax_ms">
                        · 🔥 高潮 {{ formatTimelineMs(asset.metadata.climax_ms) }}
                      </template>
                    </span>
                  </div>
                  <div class="cc-export-card-actions">
                    <button type="button" class="cc-btn is-sm" @click="previewUploadedBgm(asset.id)">
                      {{ playingBgmKey === `asset:${asset.id}` ? '停止' : '试听' }}
                    </button>
                    <button
                      type="button"
                      class="cc-btn is-sm"
                      :class="{ 'is-primary': bgmAudioId === asset.id }"
                      @click="selectUploadedBgm(asset.id)"
                    >
                      {{ bgmAudioId === asset.id ? '已选用' : '选用' }}
                    </button>
                  </div>
                </div>
              </div>
            </div>

            <AIBgmComposerPanel
              v-else
              :enabled="aiBgmEnabled"
              :board-id="boardId"
              :models="aiBgmModels"
              :preset-tags="aiBgmPresetTags"
              :assets="allBgmAssets"
              :selected-audio-id="bgmAudioId"
              :playing-bgm-key="playingBgmKey"
              :director-preset-tag="bgmPresetTagHint"
              :director-prompt-hint="bgmPromptHint"
              @select-asset="handleSelectAiBgmAsset"
              @preview-asset="previewUploadedBgm"
              @delete-asset="handleDeleteBgmAsset"
              @assets-changed="refreshBgmLibrary"
              @asset-completed="handleAiBgmCompleted"
            />

            <!-- Manual Waveform & Fade-out Editor (0:00 native start by default) -->
            <BgmWaveformAligner
              v-if="selectedBgmMeta"
              :track-title="selectedBgmMeta.title"
              :source-badge="selectedBgmMeta.badge"
              :source-badge-tone="selectedBgmMeta.badgeTone"
              :bgm-duration-ms="selectedBgmMeta.durationMs"
              :energy-curve="selectedBgmMeta.energyCurve"
              :intro-ms="selectedBgmMeta.introMs"
              :build-ms="selectedBgmMeta.buildMs"
              :climax-ms="selectedBgmMeta.climaxMs"
              :video-total-ms="estimatedTotalMs"
              :start-offset-ms="bgmStartOffsetMs"
              :fade-out-ms="bgmFadeOutMs"
              :climax-shot-index="effectiveClimaxShotIndex"
              :shot-options="alignerShotOptions"
              :is-playing-preview="playingBgmKey === selectedBgmPreviewKey"
              :preview-current-ms="previewCurrentMs"
              @update:start-offset-ms="onManualBgmOffsetChange"
              @update:climax-shot-index="climaxShotIndex = $event"
              @toggle-preview="toggleSelectedBgmWindowPreview"
              @seek-preview="seekSelectedBgmPreview"
            />

            <!-- Seedance / Video Native Audio Anti-Conflict Presets -->
            <div v-if="bgmPresetId || bgmAudioId" class="cc-bgm-orig-audio-bar">
              <div class="cc-bgm-orig-audio-head">
                <strong>视频原声处理</strong>
                <span class="cc-vo-meta">防止 Seedance 等视频模型自带背景音与所选 BGM 叠音打架</span>
              </div>
              <div class="cc-bgm-orig-audio-pills" role="group" aria-label="视频原声防冲突预设">
                <button
                  type="button"
                  class="cc-btn is-sm"
                  :class="{ 'is-primary': videoAudioPreset === 'muted' }"
                  @click="setAllVideoVolume(0)"
                >
                  静音视频原声（推荐）
                </button>
                <button
                  type="button"
                  class="cc-btn is-sm"
                  :class="{ 'is-primary': videoAudioPreset === 'ambient' }"
                  @click="setAllVideoVolume(0.25)"
                >
                  轻留 25% 环境音
                </button>
                <button
                  type="button"
                  class="cc-btn is-sm"
                  :class="{ 'is-primary': videoAudioPreset === 'full' }"
                  @click="setAllVideoVolume(1.0)"
                >
                  保留 100% 原声
                </button>
              </div>
            </div>

            <div v-if="bgmPresetId || bgmAudioId" class="cc-export-bgm-mixer">
              <label class="cc-vo-field">
                <span>BGM 音量（{{ Math.round(bgmVolume * 100) }}%）</span>
                <input v-model.number="bgmVolume" type="range" min="0.05" max="1" step="0.05" />
              </label>
              <label class="cc-vo-field">
                <span>开场淡入 (ms · 0=原汁原味)</span>
                <input v-model.number="bgmFadeInMs" type="number" min="0" max="5000" step="100" class="cc-vo-select" />
              </label>
              <label class="cc-vo-field">
                <span>结尾渐弱 (ms · 平滑曲线)</span>
                <input v-model.number="bgmFadeOutMs" type="number" min="0" max="5000" step="100" class="cc-vo-select" />
              </label>
              <label class="cc-dir-adv-check">
                <input v-model="bgmLoop" type="checkbox" />
                <span>曲长不足时自动循环</span>
              </label>
              <label class="cc-dir-adv-check">
                <input v-model="bgmDucking" type="checkbox" />
                <span>人声闪避（检测到 TTS 旁白时自动压低 BGM）</span>
              </label>
            </div>
            <audio
              ref="bgmPreviewAudioRef"
              class="sr-only"
              @timeupdate="onPreviewTimeUpdate"
              @ended="onPreviewEnded"
            />
          </section>

          <!-- TAB 3: Subtitles -->
          <section v-else-if="activeTab === 'subtitles'" class="cc-export-pane">
            <div class="cc-export-card-top">
              <label class="cc-dir-adv-check">
                <input v-model="subtitlesEnabled" type="checkbox" />
                <span><b>在成片中烧录字幕（内置中文字体）</b></span>
              </label>
              <div class="cc-export-card-actions">
                <button type="button" class="cc-btn is-sm is-primary" @click="regenerateSubtitles">
                  从分镜旁白一键生成
                </button>
                <button type="button" class="cc-btn is-sm" @click="addManualCue">+ 添加一条</button>
              </div>
            </div>

            <div class="cc-export-style-grid">
              <button
                v-for="preset in SUBTITLE_STYLE_PRESETS"
                :key="preset.id"
                type="button"
                class="cc-export-style-card"
                :class="{ 'is-active': subtitleStyle === preset.id }"
                @click="subtitleStyle = preset.id"
              >
                <strong>{{ preset.label }}</strong>
                <span>{{ preset.desc }}</span>
              </button>
            </div>

            <div v-if="subtitleCues.length === 0" class="cc-hint-box">
              暂无字幕条。可点击上方「从分镜旁白一键生成」自动按分镜时长对齐，或点击「+ 添加一条」手动填写。
            </div>
            <ul v-else class="cc-export-list">
              <li v-for="(cue, idx) in subtitleCues" :key="idx" class="cc-export-cue-row">
                <div class="cc-export-cue-times">
                  <input
                    type="number"
                    min="0"
                    step="100"
                    class="cc-vo-select"
                    aria-label="起始毫秒"
                    :value="cue.start_ms"
                    @input="cue.start_ms = Number(($event.target as HTMLInputElement).value) || 0"
                  />
                  <span>→</span>
                  <input
                    type="number"
                    min="100"
                    step="100"
                    class="cc-vo-select"
                    aria-label="结束毫秒"
                    :value="cue.end_ms"
                    @input="cue.end_ms = Number(($event.target as HTMLInputElement).value) || 0"
                  />
                  <span class="cc-vo-meta">{{ formatTimelineMs(cue.start_ms) }} - {{ formatTimelineMs(cue.end_ms) }}</span>
                  <button type="button" class="cc-vo-clear-btn" @click="subtitleCues.splice(idx, 1)">删除</button>
                </div>
                <input
                  v-model="cue.text"
                  type="text"
                  maxlength="240"
                  class="cc-note-input"
                  placeholder="输入字幕内容…"
                />
              </li>
            </ul>
          </section>

          <!-- TAB 4: Brand Logo Overlays & Outro Card -->
          <section v-else class="cc-export-pane">
            <div class="cc-export-upload-bar">
              <input
                ref="overlayFileInputRef"
                type="file"
                accept="image/png,image/webp,image/jpeg,image/svg+xml,.png,.webp,.jpg,.svg"
                class="sr-only"
                @change="onUploadOverlayFile"
              />
              <button
                type="button"
                class="cc-btn is-primary is-sm"
                :disabled="uploadingOverlay"
                @click="overlayFileInputRef?.click()"
              >
                {{ uploadingOverlay ? '上传中…' : '+ 上传透明 Logo / 图标（PNG / WebP / SVG，≤ 5MB）' }}
              </button>
              <span v-if="overlayUploadError" class="cc-vo-err">{{ overlayUploadError }}</span>
            </div>

            <div v-if="overlayLibrary.length" class="cc-export-overlay-lib">
              <div v-for="ov in overlayLibrary" :key="ov.id" class="cc-export-overlay-chip">
                <img v-if="overlayThumbUrls[ov.id]" :src="overlayThumbUrls[ov.id]" :alt="ov.title" class="cc-export-overlay-img" />
                <span class="cc-export-overlay-name" :title="ov.title">{{ ov.title }}</span>
                <button
                  type="button"
                  class="cc-btn is-sm"
                  :disabled="placedOverlays.length >= 3"
                  @click="addPlacedOverlay(ov.id)"
                >
                  + 叠加
                </button>
                <button type="button" class="cc-vo-clear-btn" @click="deleteOverlayAsset(ov.id)">删</button>
              </div>
            </div>

            <div v-if="placedOverlays.length" class="cc-export-list">
              <div v-for="(ov, idx) in placedOverlays" :key="`${ov.overlay_id}-${idx}`" class="cc-export-card">
                <div class="cc-export-card-top">
                  <strong>贴片 {{ idx + 1 }}：{{ overlayTitleById(ov.overlay_id) }}</strong>
                  <button type="button" class="cc-vo-clear-btn" @click="placedOverlays.splice(idx, 1)">移除</button>
                </div>
                <div class="cc-export-clip-controls">
                  <label class="cc-vo-field">
                    <span>位置</span>
                    <select v-model="ov.position" class="cc-vo-select">
                      <option value="top-right">右上角</option>
                      <option value="top-left">左上角</option>
                      <option value="bottom-right">右下角</option>
                      <option value="bottom-left">左下角</option>
                      <option value="center">居中</option>
                    </select>
                  </label>
                  <label class="cc-vo-field">
                    <span>大小 {{ ov.scale_pct }}%</span>
                    <input v-model.number="ov.scale_pct" type="range" min="5" max="40" step="1" />
                  </label>
                  <label class="cc-vo-field">
                    <span>透明度 {{ Math.round(ov.opacity * 100) }}%</span>
                    <input v-model.number="ov.opacity" type="range" min="0.1" max="1" step="0.05" />
                  </label>
                  <label class="cc-vo-field">
                    <span>显示时段</span>
                    <select v-model="ov.timing" class="cc-vo-select">
                      <option value="all">全程角标</option>
                      <option value="intro">片头 3 秒</option>
                      <option value="outro">片尾 3 秒</option>
                    </select>
                  </label>
                </div>
              </div>
            </div>

            <div class="cc-export-card">
              <label class="cc-dir-adv-check">
                <input v-model="outroEnabled" type="checkbox" />
                <span><b>附加简易片尾卡（标题 / 副标题 / Logo，2.5 秒）</b></span>
              </label>
              <div v-if="outroEnabled" class="cc-export-format-grid" style="margin-top: 8px">
                <label class="cc-vo-field">
                  <span>片尾主标题</span>
                  <input v-model="outroTitle" type="text" maxlength="80" class="cc-note-input" placeholder="例如：Sub2API Studio" />
                </label>
                <label class="cc-vo-field">
                  <span>副标题 / 标语</span>
                  <input v-model="outroSubtitle" type="text" maxlength="140" class="cc-note-input" placeholder="例如：AI 创作无限可能" />
                </label>
                <label class="cc-vo-field">
                  <span>片尾居中 Logo</span>
                  <select v-model="outroOverlayId" class="cc-vo-select">
                    <option value="">无 Logo</option>
                    <option v-for="ov in overlayLibrary" :key="ov.id" :value="ov.id">{{ ov.title }}</option>
                  </select>
                </label>
              </div>
            </div>
          </section>

          <!-- Export Jobs History & Final Delivery Card -->
          <section v-if="exportJobs.length || previewVideoUrl" class="cc-export-history">
            <div v-if="latestCompletedExport" class="cc-export-final-card">
              <div class="cc-export-final-copy">
                <span class="cc-bgm-badge is-accent">最终成片已交付 · 音画合一 MP4</span>
                <strong>{{ latestCompletedExport.title || '最终成片' }}</strong>
                <span class="cc-vo-meta">
                  {{ latestCompletedExport.aspect_ratio }} · {{ latestCompletedExport.resolution }}
                  <template v-if="latestCompletedExport.duration_ms">
                    · {{ formatAudioDuration(latestCompletedExport.duration_ms) }}
                  </template>
                  <template v-if="latestCompletedExport.byte_size">
                    · {{ formatByteSize(latestCompletedExport.byte_size) }}
                  </template>
                </span>
              </div>
              <div class="cc-export-card-actions">
                <button type="button" class="cc-btn is-sm" @click="previewExport(latestCompletedExport.id)">
                  在线预览成片
                </button>
                <button type="button" class="cc-btn is-sm" data-test="cc-export-publish-gallery-latest" @click="openPublishGallery(latestCompletedExport)">
                  发布到画廊
                </button>
                <button type="button" class="cc-btn is-sm is-primary" @click="downloadExport(latestCompletedExport)">
                  下载最终 MP4 成片
                </button>
              </div>
            </div>

            <div class="cc-export-card-top">
              <strong>导出成片记录（保留 7 天）</strong>
              <button type="button" class="cc-btn is-sm" @click="refreshExports">刷新状态</button>
            </div>

            <div v-if="previewVideoUrl" class="cc-export-video-preview">
              <video class="cc-export-video-el" controls :src="previewVideoUrl" />
            </div>

            <ul class="cc-export-list">
              <li v-for="job in exportJobs.slice(0, 6)" :key="job.id" class="cc-export-track-row">
                <div>
                  <strong>{{ job.title || '成片导出' }}</strong>
                  <span class="cc-vo-meta" style="margin-left: 8px">
                    {{ job.aspect_ratio }} · {{ job.resolution }}
                    <template v-if="job.duration_ms"> · {{ formatAudioDuration(job.duration_ms) }}</template>
                    <template v-if="job.byte_size"> · {{ formatByteSize(job.byte_size) }}</template>
                  </span>
                  <p v-if="job.error_message" class="cc-vo-err">{{ job.error_message }}</p>
                </div>
                <div class="cc-export-card-actions">
                  <span v-if="job.status === 'queued' || job.status === 'running'" class="cc-pill is-live-pulse">
                    合成中 {{ job.progress_pct }}%
                  </span>
                  <span v-else-if="job.status === 'completed'" class="cc-pill is-ready">已完成</span>
                  <span v-else class="cc-pill is-warn">失败</span>
                  <template v-if="job.status === 'completed'">
                    <button type="button" class="cc-btn is-sm" @click="previewExport(job.id)">播放</button>
                    <button type="button" class="cc-btn is-sm" data-test="cc-export-publish-gallery" @click="openPublishGallery(job)">发布到画廊</button>
                    <button type="button" class="cc-btn is-sm is-primary" @click="downloadExport(job)">下载 MP4</button>
                  </template>
                </div>
              </li>
            </ul>
          </section>
        </div>

        <div class="cc-export-foot" aria-label="本地导出">
          <button type="button" class="cc-btn is-sm" :disabled="!enabledClipCount" @click="downloadLocal('project')">
            导出 TT Cut 工程（project.json）
          </button>
          <button type="button" class="cc-btn is-sm" :disabled="!hasLocalSubtitles" @click="downloadLocal('srt')">
            下载 SRT 字幕（.srt）
          </button>
          <span class="cc-vo-meta" role="status">
            {{ localMessage || (hasLocalSubtitles ? '本地生成 · 工程不含素材文件' : '暂无字幕，请添加字幕或填写分镜旁白') }}
          </span>
        </div>
        <footer class="cc-export-foot">
          <div class="cc-vo-meta">
            已选 <b>{{ enabledClipCount }}</b> 镜 · 预计成片约 <b>{{ estimatedTotalSec }}s</b>
            <span v-if="submitError" class="cc-vo-err" style="margin-left: 10px">{{ submitError }}</span>
          </div>
          <button
            type="button"
            class="cc-btn is-primary"
            :disabled="submitting || enabledClipCount === 0 || hasActiveJob || capabilities?.enabled === false"
            @click="submitExport"
          >
            {{
              submitting
                ? '正在提交导出…'
                : hasActiveJob
                  ? '导出合成进行中…'
                  : capabilities?.enabled === false
                    ? '导出开关未开启'
                    : '开始异步合成导出 MP4'
            }}
          </button>
        </footer>
      </aside>
    </div>
    <GalleryPublishModal
      v-if="galleryPublishSource"
      :open="true"
      :source="galleryPublishSource"
      @close="galleryPublishSource = null"
    />
  </Teleport>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { compileCanvasToTTCutProject, compileSubtitlesToSrt } from './ttcutExport'
import type { CanvasDocument } from './types'
import AIBgmComposerPanel from './AIBgmComposerPanel.vue'
import BgmWaveformAligner, { type AlignerShotOption } from './BgmWaveformAligner.vue'
import GalleryPublishModal from '@/features/gallery/GalleryPublishModal.vue'
import type { GalleryPublishSource } from '@/api/gallery'
import {
  audioStudioApi,
  formatAudioDuration,
  type AudioStudioBGMPresetTag,
  type AudioStudioModel,
  type AudioStudioPresetTrack,
  type CanvasAudioAsset,
} from './audioApi'
import {
  buildAutoSubtitleCues,
  canvasExportApi,
  computeClipTimelineRanges,
  formatByteSize,
  formatTimelineMs,
  SUBTITLE_STYLE_PRESETS,
  type CanvasAspectRatio,
  type CanvasAssemblyClip,
  type CanvasAssemblyOverlay,
  type CanvasAssemblySpec,
  type CanvasExportCapabilities,
  type CanvasExportJob,
  type CanvasExportResolution,
  type CanvasFitMode,
  type CanvasOverlayAsset,
  type CanvasSubtitleCue,
  type CanvasSubtitleStyle,
} from './exportApi'
import { getApiErrorMessage } from './api'

export interface AssemblySourceShot {
  readonly nodeId: string
  readonly videoId: string
  readonly title: string
  readonly durationMs: number
  readonly narration?: string
  readonly voiceoverAudioId?: string
}

interface EditableClip {
  key: string
  saved?: CanvasAssemblyClip
  nodeId: string
  videoId: string
  title: string
  durationMs: number
  narration: string
  voiceoverAudioId: string
  enabled: boolean
  videoVolume: number
  trimStartSec: number
  trimEndSec: number
  transition: 'none' | 'fade'
}

const props = defineProps<{
  open: boolean
  boardId: string
  boardTitle: string
  boardRevision?: number
  shots: readonly AssemblySourceShot[]
  initialAssembly?: CanvasAssemblySpec
  initialTab?: 'clips' | 'bgm' | 'subtitles' | 'overlays'
}>()

const emit = defineEmits<{
  close: []
  openReel: []
}>()

const activeTab = ref<'clips' | 'bgm' | 'subtitles' | 'overlays'>('clips')
const bgmSourceTab = ref<'preset' | 'upload' | 'ai'>('preset')

const capabilities = ref<CanvasExportCapabilities | null>(null)
const presetTracks = ref<readonly AudioStudioPresetTrack[]>([])
const allBgmAssets = ref<readonly CanvasAudioAsset[]>([])
const aiBgmEnabled = ref(false)
const aiBgmModels = ref<readonly AudioStudioModel[]>([])
const aiBgmPresetTags = ref<readonly AudioStudioBGMPresetTag[]>([])
const overlayLibrary = ref<readonly CanvasOverlayAsset[]>([])
const overlayThumbUrls = reactive<Record<string, string>>({})
const exportJobs = ref<readonly CanvasExportJob[]>([])
const loadError = ref('')

const uploadedBgms = computed(() => allBgmAssets.value.filter(a => a.source !== 'ai_bgm_generated'))

// Assembly state
const aspectRatio = ref<CanvasAspectRatio>('16:9')
const resolution = ref<CanvasExportResolution>('720p')
const fitMode = ref<CanvasFitMode>('cover')
const clips = ref<EditableClip[]>([])
const climaxShotIndex = ref<number | undefined>(undefined)

const bgmPresetId = ref('')
const bgmAudioId = ref('')
const bgmPresetTagHint = ref('')
const bgmPromptHint = ref('')
const bgmStartOffsetMs = ref(0)
const bgmVolume = ref(0.28)
const bgmFadeInMs = ref(0)
const bgmFadeOutMs = ref(2000)
const bgmLoop = ref(true)
const bgmDucking = ref(true)
const userTouchedVideoAudio = ref(false)
const directorRecipeApplied = ref(false)
let lastHydratedSignature = ''

const subtitlesEnabled = ref(true)
const subtitleStyle = ref<CanvasSubtitleStyle>('outline')
const subtitleCues = ref<CanvasSubtitleCue[]>([])

const placedOverlays = ref<CanvasAssemblyOverlay[]>([])
const outroEnabled = ref(false)
const outroTitle = ref('')
const outroSubtitle = ref('')
const outroOverlayId = ref('')

const uploadingBgm = ref(false)
const bgmUploadError = ref('')
const bgmFileInputRef = ref<HTMLInputElement | null>(null)
const bgmPreviewAudioRef = ref<HTMLAudioElement | null>(null)
const playingBgmKey = ref('')
const previewCurrentMs = ref<number | null>(null)
const previewWindowEndMs = ref<number | null>(null)
const bgmBlobCache = new Map<string, string>()

const uploadingOverlay = ref(false)
const overlayUploadError = ref('')
const overlayFileInputRef = ref<HTMLInputElement | null>(null)

const submitting = ref(false)
const submitError = ref('')
const previewVideoUrl = ref('')
let pollTimer: ReturnType<typeof setInterval> | null = null

const localMessage = ref('')
const hasLocalSubtitles = computed(() => clips.value.some(c => c.enabled) && (
  (subtitlesEnabled.value && subtitleCues.value.some(c => c.text.trim() && c.end_ms > c.start_ms)) ||
  clips.value.some(c => c.enabled && c.narration.trim())
))
const enabledClipCount = computed(() => clips.value.filter(c => c.enabled).length)
const hasActiveJob = computed(() => exportJobs.value.some(j => j.status === 'queued' || j.status === 'running'))
const latestCompletedExport = computed<CanvasExportJob | null>(
  () => exportJobs.value.find(j => j.status === 'completed') ?? null,
)

const videoAudioPreset = computed<'muted' | 'ambient' | 'full' | 'custom'>(() => {
  const active = clips.value.filter(c => c.enabled)
  if (active.length === 0) return 'muted'
  if (active.every(c => c.videoVolume <= 0.01)) return 'muted'
  if (active.every(c => Math.abs(c.videoVolume - 0.25) <= 0.04)) return 'ambient'
  if (active.every(c => c.videoVolume >= 0.95)) return 'full'
  return 'custom'
})

const clipTimelineInfo = computed(() =>
  computeClipTimelineRanges(
    clips.value.map(c => ({
      enabled: c.enabled,
      durationMs: c.durationMs,
      trimStartMs: Math.round((c.trimStartSec || 0) * 1000),
      trimEndMs: Math.round((c.trimEndSec || 0) * 1000),
      transition: c.transition,
      transitionMs: 400,
    })),
    outroEnabled.value ? 2500 : 0,
  ),
)

const estimatedTotalMs = computed(() => clipTimelineInfo.value.totalMs)

const estimatedTotalSec = computed(() => Math.round(estimatedTotalMs.value / 100) / 10)

const alignerShotOptions = computed<AlignerShotOption[]>(() =>
  clipTimelineInfo.value.ranges.map(r => {
    const clip = clips.value[r.index]
    return {
      index: r.index,
      title: clip?.title || `镜 ${r.index + 1}`,
      startMs: r.startMs,
      endMs: r.endMs,
      climaxOffsetMs: r.centerMs,
    }
  }),
)

const effectiveClimaxShotIndex = computed(() => {
  if (
    typeof climaxShotIndex.value === 'number' &&
    alignerShotOptions.value.some(opt => opt.index === climaxShotIndex.value)
  ) {
    return climaxShotIndex.value
  }
  if (alignerShotOptions.value.length === 0) return 0
  const fallbackPos =
    alignerShotOptions.value.length >= 3 ? alignerShotOptions.value.length - 2 : alignerShotOptions.value.length - 1
  return alignerShotOptions.value[fallbackPos]!.index
})

const selectedBgmPreviewKey = computed(() => {
  if (bgmAudioId.value) return `asset:${bgmAudioId.value}`
  if (bgmPresetId.value) return `preset:${bgmPresetId.value}`
  return ''
})

const selectedBgmMeta = computed(() => {
  if (bgmAudioId.value) {
    const asset = allBgmAssets.value.find(a => a.id === bgmAudioId.value)
    if (!asset) return null
    const isAi = asset.source === 'ai_bgm_generated'
    const badge = isAi
      ? asset.metadata?.take_label
        ? `AI 原创 · 版本 ${asset.metadata.take_label}`
        : 'AI 原创配乐'
      : '本地上传'
    const badgeTone: 'accent' | 'amber' | 'neutral' = isAi ? 'accent' : 'neutral'
    return {
      title: asset.title,
      badge,
      badgeTone,
      durationMs: asset.duration_ms || 180_000,
      energyCurve: asset.metadata?.energy_curve ?? [],
      introMs: asset.metadata?.intro_ms ?? 0,
      buildMs: asset.metadata?.build_ms ?? 0,
      climaxMs: asset.metadata?.climax_ms ?? 0,
    }
  }
  if (bgmPresetId.value) {
    const track = presetTracks.value.find(t => t.id === bgmPresetId.value)
    if (!track) return null
    return {
      title: track.title,
      badge: `情绪曲库 · ${track.mood}`,
      badgeTone: 'neutral' as const,
      durationMs: track.duration_ms || 20_000,
      energyCurve: [] as readonly number[],
      introMs: 0,
      buildMs: 0,
      climaxMs: 0,
    }
  }
  return null
})

const TABS = computed(() => [
  { id: 'clips' as const, label: '1. 镜头串片', badge: enabledClipCount.value || '' },
  { id: 'bgm' as const, label: '2. 配乐 BGM', badge: bgmPresetId.value || bgmAudioId.value ? '1' : '' },
  { id: 'subtitles' as const, label: '3. 自动字幕', badge: subtitlesEnabled.value && subtitleCues.value.length ? subtitleCues.value.length : '' },
  { id: 'overlays' as const, label: '4. Logo 与片尾', badge: placedOverlays.value.length || '' },
])

function syncClipsFromShots(): void {
  const existingMap = new Map(clips.value.map(c => [c.nodeId + ':' + c.videoId, c]))
  clips.value = props.shots.map((shot, idx) => {
    const prev = existingMap.get(shot.nodeId + ':' + shot.videoId)
    if (prev) {
      return {
        ...prev,
        title: shot.title,
        narration: shot.narration || '',
        voiceoverAudioId: shot.voiceoverAudioId || '',
        durationMs: shot.durationMs || prev.durationMs,
      }
    }
    return {
      key: `${shot.nodeId}:${shot.videoId}`,
      nodeId: shot.nodeId,
      videoId: shot.videoId,
      title: shot.title,
      durationMs: shot.durationMs || 5000,
      narration: shot.narration || '',
      voiceoverAudioId: shot.voiceoverAudioId || '',
      enabled: true,
      videoVolume: bgmAudioId.value || bgmPresetId.value ? 0 : shot.voiceoverAudioId ? 0.3 : 1.0,
      trimStartSec: 0,
      trimEndSec: 0,
      transition: idx > 0 ? 'fade' : 'none',
    }
  })
  const authored = props.initialAssembly?.clips
  if (authored?.length && existingMap.size === 0) {
    const available = clips.value
    const matchedKeys = new Set<string>()
    const ordered = authored.flatMap((saved, i): EditableClip[] => {
      const videoId = saved.video_id || saved.take_id
      const clip = available.find(c => (!videoId || c.videoId === videoId) && (!saved.node_id || saved.node_id === c.nodeId))
      if (!clip) {
        localMessage.value = '有已编排素材不可用，已跳过，请核对分镜列表。'
        return []
      }
      matchedKeys.add(clip.nodeId + ':' + clip.videoId)
      return [{
        ...clip, saved, key: clip.key + ':' + i, enabled: saved.enabled !== false,
        videoVolume: saved.video_volume, transition: saved.transition ?? 'none',
        trimStartSec: (saved.trim_start_ms || 0) / 1000, trimEndSec: (saved.trim_end_ms || 0) / 1000,
        voiceoverAudioId: saved.voiceover_audio_id || clip.voiceoverAudioId,
      }]
    })
    const additions = available
      .filter(c => !matchedKeys.has(c.nodeId + ':' + c.videoId))
      .map(c => ({ ...c, enabled: false }))
    clips.value = [...ordered, ...additions]
  }
  if (subtitleCues.value.length === 0 && clips.value.some(c => c.narration.trim())) {
    regenerateSubtitles()
  }
}

function moveClip(index: number, delta: -1 | 1): void {
  const target = index + delta
  if (target < 0 || target >= clips.value.length) return
  const arr = [...clips.value]
  const [moved] = arr.splice(index, 1)
  arr.splice(target, 0, moved!)
  clips.value = arr
}

function regenerateSubtitles(): void {
  const maxChars = aspectRatio.value === '9:16' ? 13 : 18
  subtitleCues.value = buildAutoSubtitleCues(
    clips.value.map(c => ({
      enabled: c.enabled,
      durationMs: c.durationMs,
      trimStartMs: Math.round((c.trimStartSec || 0) * 1000),
      trimEndMs: Math.round((c.trimEndSec || 0) * 1000),
      transition: c.transition,
      transitionMs: 400,
      narration: c.narration,
    })),
    maxChars,
  )
}

function addManualCue(): void {
  const lastEnd = subtitleCues.value.length ? subtitleCues.value[subtitleCues.value.length - 1]!.end_ms : 0
  subtitleCues.value.push({ start_ms: lastEnd, end_ms: lastEnd + 2500, text: '' })
}

function stopBgmPreview(): void {
  bgmPreviewAudioRef.value?.pause()
  playingBgmKey.value = ''
  previewCurrentMs.value = null
  previewWindowEndMs.value = null
}

function setAllVideoVolume(volume: number): void {
  const clamped = Math.max(0, Math.min(1, Number(volume)))
  userTouchedVideoAudio.value = true
  for (const clip of clips.value) {
    if (clip.enabled) {
      clip.videoVolume = clamped
    }
  }
}

function applyDefaultMuteForBgm(hadBgmBefore: boolean): void {
  if (hadBgmBefore || userTouchedVideoAudio.value) return
  for (const clip of clips.value) {
    if (clip.enabled) {
      clip.videoVolume = 0
    }
  }
}

function onManualBgmOffsetChange(nextOffsetMs: number): void {
  const prev = bgmStartOffsetMs.value
  const next = Math.max(0, Math.round(nextOffsetMs))
  bgmStartOffsetMs.value = next
  // When user manually drags away from 0:00, apply a smooth 1200ms fade-in to avoid harsh mid-bar entry.
  // When user returns to 0:00, restore native 0ms intro if fade-in was auto-applied.
  if (prev === 0 && next > 0 && bgmFadeInMs.value === 0) {
    bgmFadeInMs.value = 1200
  } else if (prev > 0 && next === 0 && bgmFadeInMs.value === 1200) {
    bgmFadeInMs.value = 0
  }
}

function resetBgmOffsetToNativeStart(): void {
  const prev = bgmStartOffsetMs.value
  bgmStartOffsetMs.value = 0
  if (prev > 0 && bgmFadeInMs.value === 1200) {
    bgmFadeInMs.value = 0
  }
}

function clearBgm(): void {
  stopBgmPreview()
  bgmPresetId.value = ''
  bgmAudioId.value = ''
  resetBgmOffsetToNativeStart()
}

function selectPresetBgm(id: string): void {
  const hadBgm = Boolean(bgmPresetId.value || bgmAudioId.value)
  stopBgmPreview()
  bgmPresetId.value = id
  bgmAudioId.value = ''
  resetBgmOffsetToNativeStart()
  applyDefaultMuteForBgm(hadBgm)
}

function selectUploadedBgm(id: string): void {
  const hadBgm = Boolean(bgmPresetId.value || bgmAudioId.value)
  stopBgmPreview()
  bgmAudioId.value = id
  bgmPresetId.value = ''
  resetBgmOffsetToNativeStart()
  applyDefaultMuteForBgm(hadBgm)
}

function handleSelectAiBgmAsset(asset: CanvasAudioAsset): void {
  const hadBgm = Boolean(bgmPresetId.value || bgmAudioId.value)
  const prevId = bgmAudioId.value
  bgmAudioId.value = asset.id
  bgmPresetId.value = ''
  if (asset.metadata?.preset_tag) {
    bgmPresetTagHint.value = asset.metadata.preset_tag
  }
  if (prevId !== asset.id) {
    stopBgmPreview()
    resetBgmOffsetToNativeStart()
  }
  applyDefaultMuteForBgm(hadBgm)
}

async function handleAiBgmCompleted(asset: CanvasAudioAsset): Promise<void> {
  await refreshBgmLibrary()
  handleSelectAiBgmAsset(asset)
}

async function handleDeleteBgmAsset(assetId: string): Promise<void> {
  try {
    await audioStudioApi.deleteAsset(assetId)
    allBgmAssets.value = allBgmAssets.value.filter(a => a.id !== assetId)
    if (bgmAudioId.value === assetId) {
      clearBgm()
    }
  } catch {
    // ignore delete failure
  }
}

async function refreshBgmLibrary(): Promise<void> {
  try {
    const [bgmAssets, audioCat] = await Promise.all([
      audioStudioApi.listAssets({ kind: 'bgm', limit: 60 }).catch(() => allBgmAssets.value),
      audioStudioApi.catalog().catch(() => null),
    ])
    allBgmAssets.value = bgmAssets
    if (audioCat) {
      aiBgmEnabled.value = Boolean(audioCat.bgm_enabled)
      aiBgmModels.value = audioCat.bgm_models ?? []
      aiBgmPresetTags.value = audioCat.bgm_preset_tags ?? []
    }
  } catch {
    // ignore transient refresh failure
  }
}

async function previewPresetTrack(id: string): Promise<void> {
  const key = `preset:${id}`
  await playBgmKey(key, () => canvasExportApi.fetchPresetBGMBobUrl(id))
}

async function previewUploadedBgm(id: string): Promise<void> {
  const key = `asset:${id}`
  await playBgmKey(key, () => audioStudioApi.fetchAssetBlobUrl(id))
}

async function toggleSelectedBgmWindowPreview(startMs: number, endMs: number): Promise<void> {
  const key = selectedBgmPreviewKey.value
  if (!key) return
  if (playingBgmKey.value === key) {
    stopBgmPreview()
    return
  }
  const loader = bgmAudioId.value
    ? () => audioStudioApi.fetchAssetBlobUrl(bgmAudioId.value)
    : () => canvasExportApi.fetchPresetBGMBobUrl(bgmPresetId.value)
  await playBgmKey(key, loader, startMs, endMs)
}

function seekSelectedBgmPreview(ms: number): void {
  const el = bgmPreviewAudioRef.value
  if (!el || playingBgmKey.value !== selectedBgmPreviewKey.value) return
  el.currentTime = Math.max(0, ms / 1000)
  previewCurrentMs.value = ms
  previewWindowEndMs.value = ms + estimatedTotalMs.value
}

function onPreviewTimeUpdate(): void {
  const el = bgmPreviewAudioRef.value
  if (!el || !playingBgmKey.value) return
  const curMs = Math.round(el.currentTime * 1000)
  previewCurrentMs.value = curMs
  if (previewWindowEndMs.value !== null && curMs >= previewWindowEndMs.value) {
    stopBgmPreview()
  }
}

function onPreviewEnded(): void {
  stopBgmPreview()
}

async function playBgmKey(
  key: string,
  loader: () => Promise<string>,
  startMs = 0,
  endMs: number | null = null,
): Promise<void> {
  const el = bgmPreviewAudioRef.value
  if (!el) return
  if (playingBgmKey.value === key && startMs === 0 && endMs === null) {
    stopBgmPreview()
    return
  }
  try {
    let url = bgmBlobCache.get(key)
    if (!url) {
      url = await loader()
      bgmBlobCache.set(key, url)
    }
    if (el.src !== url) {
      el.src = url
    }
    el.currentTime = Math.max(0, startMs / 1000)
    playingBgmKey.value = key
    previewCurrentMs.value = startMs
    previewWindowEndMs.value = endMs
    await el.play()
  } catch {
    stopBgmPreview()
  }
}

async function onUploadBgmFile(ev: Event): Promise<void> {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  uploadingBgm.value = true
  bgmUploadError.value = ''
  try {
    const asset = await audioStudioApi.uploadAudio(file, { kind: 'bgm', board_id: props.boardId })
    allBgmAssets.value = [asset, ...allBgmAssets.value]
    selectUploadedBgm(asset.id)
  } catch (err) {
    bgmUploadError.value = getApiErrorMessage(err, '上传 BGM 失败')
  } finally {
    uploadingBgm.value = false
  }
}

async function loadOverlayThumb(id: string): Promise<void> {
  if (overlayThumbUrls[id]) return
  try {
    overlayThumbUrls[id] = await canvasExportApi.fetchOverlayBlobUrl(id)
  } catch {
    // ignore thumbnail fetch error
  }
}

async function onUploadOverlayFile(ev: Event): Promise<void> {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  uploadingOverlay.value = true
  overlayUploadError.value = ''
  try {
    const asset = await canvasExportApi.uploadOverlay(file)
    overlayLibrary.value = [asset, ...overlayLibrary.value]
    void loadOverlayThumb(asset.id)
    if (placedOverlays.value.length < 3) {
      addPlacedOverlay(asset.id)
    }
  } catch (err) {
    overlayUploadError.value = getApiErrorMessage(err, '上传 Logo 贴片失败')
  } finally {
    uploadingOverlay.value = false
  }
}

function addPlacedOverlay(overlayId: string): void {
  if (placedOverlays.value.length >= 3) return
  placedOverlays.value.push({
    overlay_id: overlayId,
    position: placedOverlays.value.length === 0 ? 'top-right' : 'bottom-left',
    margin_pct: 4,
    scale_pct: 12,
    opacity: 0.9,
    timing: 'all',
  })
}

async function deleteOverlayAsset(overlayId: string): Promise<void> {
  try {
    await canvasExportApi.deleteOverlay(overlayId)
    overlayLibrary.value = overlayLibrary.value.filter(o => o.id !== overlayId)
    placedOverlays.value = placedOverlays.value.filter(o => o.overlay_id !== overlayId)
    if (outroOverlayId.value === overlayId) outroOverlayId.value = ''
  } catch {
    // ignore
  }
}

function overlayTitleById(id: string): string {
  return overlayLibrary.value.find(o => o.id === id)?.title || 'Logo 贴片'
}

async function loadDrawerData(): Promise<void> {
  loadError.value = ''
  try {
    const [caps, audioCat, bgmAssets, overlays, exportsRes] = await Promise.all([
      canvasExportApi.capabilities(),
      audioStudioApi.catalog().catch(() => null),
      audioStudioApi.listAssets({ kind: 'bgm', limit: 60 }).catch(() => []),
      canvasExportApi.listOverlays().catch(() => []),
      canvasExportApi.listExports(props.boardId).catch(() => ({ items: [], enabled: false, renderer_mode: 'local' })),
    ])
    capabilities.value = caps
    presetTracks.value = caps.preset_bgm_tracks.length ? caps.preset_bgm_tracks : audioCat?.preset_bgm_tracks ?? []
    aiBgmEnabled.value = Boolean(audioCat?.bgm_enabled)
    aiBgmModels.value = audioCat?.bgm_models ?? []
    aiBgmPresetTags.value = audioCat?.bgm_preset_tags ?? []
    allBgmAssets.value = bgmAssets
    overlayLibrary.value = overlays
    exportJobs.value = exportsRes.items
    // Focus AI BGM sub-tab when activated and the selected asset is AI-generated (or director recommended a preset tag without choosing a builtin track)
    const selectedAsset = bgmAudioId.value ? bgmAssets.find(a => a.id === bgmAudioId.value) : null
    if (aiBgmEnabled.value && (selectedAsset?.source === 'ai_bgm_generated' || (!bgmPresetId.value && !bgmAudioId.value))) {
      bgmSourceTab.value = 'ai'
    }
    for (const ov of overlays) {
      void loadOverlayThumb(ov.id)
    }
    syncPolling()
  } catch (err) {
    loadError.value = getApiErrorMessage(err, '加载合成导出配置失败')
  }
}

async function refreshExports(): Promise<void> {
  try {
    const res = await canvasExportApi.listExports(props.boardId)
    exportJobs.value = res.items
    syncPolling()
  } catch {
    // ignore transient poll error
  }
}

function syncPolling(): void {
  if (hasActiveJob.value && props.open) {
    if (!pollTimer) {
      pollTimer = setInterval(() => {
        void refreshExports()
      }, 2500)
    }
  } else if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function buildAssemblySpec(): CanvasAssemblySpec {
  const assemblyClips: CanvasAssemblyClip[] = clips.value
    .filter(c => c.enabled)
    .map((c, idx) => ({
      node_id: c.nodeId,
      video_id: c.videoId,
      ...(c.saved?.take_id ? { take_id: c.saved.take_id } : {}),
      enabled: true,
      trim_start_ms: Math.max(0, Math.round((c.trimStartSec || 0) * 1000)),
      trim_end_ms: Math.max(0, Math.round((c.trimEndSec || 0) * 1000)),
      video_volume: c.videoVolume,
      transition: idx === 0 ? 'none' : c.transition,
      transition_ms: idx === 0 || c.transition === 'none' ? 0 : c.saved?.transition_ms || 400,
      ...(c.voiceoverAudioId ? { voiceover_audio_id: c.voiceoverAudioId, voiceover_volume: c.saved?.voiceover_volume ?? 1.0 } : {}),
    }))

  const validCues = subtitleCues.value
    .filter(c => c.text.trim() && c.end_ms > c.start_ms)
    .map(c => ({ start_ms: Math.round(c.start_ms), end_ms: Math.round(c.end_ms), text: c.text.trim() }))

  return {
    aspect_ratio: aspectRatio.value,
    resolution: resolution.value,
    fit_mode: fitMode.value,
    ...(typeof climaxShotIndex.value === 'number' && climaxShotIndex.value >= 0
      ? { climax_shot_index: climaxShotIndex.value }
      : {}),
    ...(props.initialAssembly?.align_climax ? { align_climax: true } : {}),
    clips: assemblyClips,
    ...(bgmAudioId.value || bgmPresetId.value
      ? {
          bgm: {
            ...(bgmAudioId.value ? { audio_id: bgmAudioId.value } : { preset_id: bgmPresetId.value }),
            ...(bgmPresetTagHint.value ? { preset_tag: bgmPresetTagHint.value } : {}),
            ...(bgmStartOffsetMs.value > 0 ? { start_offset_ms: Math.round(bgmStartOffsetMs.value) } : {}),
            volume: bgmVolume.value,
            fade_in_ms: bgmFadeInMs.value,
            fade_out_ms: bgmFadeOutMs.value,
            loop: bgmLoop.value,
            ducking: bgmDucking.value,
          },
        }
      : {}),
    subtitles: {
      enabled: subtitlesEnabled.value && validCues.length > 0,
      style: subtitleStyle.value,
      cues: validCues,
    },
    ...(placedOverlays.value.length ? { overlays: placedOverlays.value.map(o => ({ ...o })) } : {}),
    ...(outroEnabled.value
      ? {
          outro_card: {
            enabled: true,
            title: outroTitle.value.trim(),
            subtitle: outroSubtitle.value.trim(),
            ...(outroOverlayId.value ? { overlay_id: outroOverlayId.value } : {}),
            duration_ms: 2500,
            bg_color: '#0F172A',
          },
        }
      : {}),
  }
}

function downloadLocal(format: 'project' | 'srt') {
  if (!enabledClipCount.value) return
  localMessage.value = ''
  try {
    const doc: CanvasDocument = {
      viewport: { x: 0, y: 0, zoom: 1 }, edges: [], assembly: buildAssemblySpec(),
      nodes: clips.value.map((c, i) => ({
        id: c.nodeId, kind: 'video', video_id: c.videoId, x: i, y: 0, narration: c.narration,
      })),
    }
    const options = {
      title: props.boardTitle, boardId: props.boardId, revision: props.boardRevision,
      durationsMs: Object.fromEntries([
        ...clips.value.map(c => [c.videoId, c.durationMs]),
        ...presetTracks.value.map(t => [t.id, t.duration_ms]),
        ...allBgmAssets.value.map(a => [a.id, a.duration_ms]),
      ]),
    }
    const isProject = format === 'project'
    const result = compileCanvasToTTCutProject(doc, options)
    const data = isProject ? JSON.stringify(result.project, null, 2) : compileSubtitlesToSrt(doc, options)
    if (!data) {
      localMessage.value = '没有可下载的字幕。'
      return
    }
    const type = isProject ? 'application/json' : 'application/x-subrip'
    const url = URL.createObjectURL(new Blob([data], { type: type + ';charset=utf-8' }))
    const link = document.createElement('a')
    link.href = url
    link.download = isProject ? 'project.json' : 'subtitles.srt'
    document.body.appendChild(link)
    try {
      link.click()
    } finally {
      link.remove()
      setTimeout(() => URL.revokeObjectURL(url), 5000)
    }
    localMessage.value = [isProject ? '已导出 ' + result.shotCount + ' 镜' : '已导出 ' + result.subtitleCount + ' 条字幕', ...result.warnings].join(' · ')
  } catch (error) {
    localMessage.value = error instanceof Error ? error.message : '本地导出失败，请检查分镜和字幕时间。'
  }
}

async function submitExport(): Promise<void> {
  if (submitting.value || enabledClipCount.value === 0) return
  submitting.value = true
  submitError.value = ''
  try {
    const job = await canvasExportApi.createExport(props.boardId, {
      title: `${props.boardTitle || '创作画布'} · 成片`,
      assembly: buildAssemblySpec(),
    })
    exportJobs.value = [job, ...exportJobs.value]
    syncPolling()
  } catch (err) {
    submitError.value = getApiErrorMessage(err, '提交合成导出失败')
  } finally {
    submitting.value = false
  }
}

async function previewExport(exportId: string): Promise<void> {
  try {
    if (previewVideoUrl.value) {
      URL.revokeObjectURL(previewVideoUrl.value)
      previewVideoUrl.value = ''
    }
    previewVideoUrl.value = await canvasExportApi.fetchExportVideoBlobUrl(props.boardId, exportId)
  } catch (err) {
    submitError.value = getApiErrorMessage(err, '加载成片视频失败')
  }
}

const galleryPublishSource = ref<GalleryPublishSource | null>(null)

function openPublishGallery(job: CanvasExportJob): void {
  if (job.status !== 'completed') return
  galleryPublishSource.value = {
    sourceType: 'canvas_export',
    sourceId: job.id,
    mediaType: 'video',
    defaultTitle: job.title || '画布成片',
    defaultChannel: 'canvas',
    ratio: job.aspect_ratio || undefined,
    durationMs: job.duration_ms || undefined,
  }
}

async function downloadExport(job: CanvasExportJob): Promise<void> {
  try {
    const url = await canvasExportApi.fetchExportVideoBlobUrl(props.boardId, job.id)
    const a = document.createElement('a')
    a.href = url
    a.download = `${(job.title || 'canvas-export').replace(/[^\w\u4e00-\u9fa5-]+/g, '_')}.mp4`
    document.body.appendChild(a)
    a.click()
    a.remove()
    setTimeout(() => URL.revokeObjectURL(url), 5000)
  } catch (err) {
    submitError.value = getApiErrorMessage(err, '下载成片失败')
  }
}

function closeDrawer(): void {
  stopBgmPreview()
  emit('close')
}

function hydrateFromInitialAssembly(): void {
  const spec = props.initialAssembly
  const signature = `${props.boardId}:${JSON.stringify(spec ?? null)}`
  if (signature === lastHydratedSignature) return
  lastHydratedSignature = signature
  if (!spec) {
    directorRecipeApplied.value = false
    bgmPresetTagHint.value = ''
    bgmPromptHint.value = ''
    bgmStartOffsetMs.value = 0
    climaxShotIndex.value = undefined
    return
  }
  let applied = false
  if (spec.aspect_ratio) {
    aspectRatio.value = spec.aspect_ratio
    applied = true
  }
  if (spec.resolution) {
    resolution.value = spec.resolution
    applied = true
  }
  if (spec.fit_mode) {
    fitMode.value = spec.fit_mode
    applied = true
  }
  if (typeof spec.climax_shot_index === 'number' && spec.climax_shot_index >= 0) {
    climaxShotIndex.value = Math.round(spec.climax_shot_index)
    applied = true
  }
  if (spec.bgm) {
    if (spec.bgm.audio_id) {
      bgmAudioId.value = spec.bgm.audio_id
      bgmPresetId.value = ''
      applied = true
    } else if (spec.bgm.preset_id) {
      bgmPresetId.value = spec.bgm.preset_id
      bgmAudioId.value = ''
      applied = true
    }
    if (spec.bgm.preset_tag) {
      bgmPresetTagHint.value = spec.bgm.preset_tag
      applied = true
    }
    if (spec.bgm.prompt) {
      bgmPromptHint.value = spec.bgm.prompt
      applied = true
    }
    if (typeof spec.bgm.start_offset_ms === 'number' && spec.bgm.start_offset_ms >= 0) {
      bgmStartOffsetMs.value = Math.round(spec.bgm.start_offset_ms)
    }
    if (typeof spec.bgm.volume === 'number' && spec.bgm.volume >= 0) bgmVolume.value = spec.bgm.volume
    if (typeof spec.bgm.fade_in_ms === 'number') bgmFadeInMs.value = spec.bgm.fade_in_ms
    if (typeof spec.bgm.fade_out_ms === 'number') bgmFadeOutMs.value = spec.bgm.fade_out_ms
    bgmLoop.value = spec.bgm.loop !== false
    bgmDucking.value = spec.bgm.ducking !== false
  }
  if (spec.subtitles) {
    subtitlesEnabled.value = spec.subtitles.enabled
    if (spec.subtitles.style) {
      subtitleStyle.value = spec.subtitles.style
      applied = true
    }
    if (spec.subtitles.cues?.length) {
      subtitleCues.value = spec.subtitles.cues.map(c => ({ ...c }))
      applied = true
    }
  }
  if (spec.outro_card) {
    outroEnabled.value = Boolean(spec.outro_card.enabled)
    outroTitle.value = spec.outro_card.title || ''
    outroSubtitle.value = spec.outro_card.subtitle || ''
    outroOverlayId.value = spec.outro_card.overlay_id || ''
    if (spec.outro_card.enabled || spec.outro_card.title || spec.outro_card.subtitle) {
      applied = true
    }
  }
  directorRecipeApplied.value = applied
}

watch(
  () => props.open,
  isOpen => {
    if (isOpen) {
      if (props.initialTab) {
        activeTab.value = props.initialTab
      }
      localMessage.value = ''
      hydrateFromInitialAssembly()
      syncClipsFromShots()
      void loadDrawerData()
    } else {
      stopBgmPreview()
      syncPolling()
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  if (pollTimer) clearInterval(pollTimer)
  bgmPreviewAudioRef.value?.pause()
  for (const url of bgmBlobCache.values()) URL.revokeObjectURL(url)
  for (const url of Object.values(overlayThumbUrls)) URL.revokeObjectURL(url)
  if (previewVideoUrl.value) URL.revokeObjectURL(previewVideoUrl.value)
})
</script>
