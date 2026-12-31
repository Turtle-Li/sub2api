<template>
  <aside v-show="!mobile" ref="rail" class="vs-rail" :class="transitionState !== 'idle' ? `is-${transitionState}` : ''" :aria-hidden="collapsed || undefined" aria-labelledby="vs-compose-title"></aside>
  <dialog id="vs-composer" ref="sheet" class="vs-sheet" aria-labelledby="vs-compose-title" @close="restoreFocus" @keydown.esc="onSheetEscape"></dialog>
  <Teleport v-if="rail && sheet" :to="mobile ? sheet : rail">
    <form class="vs-form" novalidate @submit.prevent="submit">
      <div class="vs-form-head wb-rail-head">
        <h2 id="vs-compose-title" ref="heading" tabindex="-1" class="wb-rail-eyebrow">
          <span class="wb-live-dot" :class="{ 'is-violet': isDigitalHumanMode }" aria-hidden="true" />
          <span>{{ isDigitalHumanMode ? '数字人演播舱' : '视频创作舱' }}</span>
        </h2>
        <button
          v-if="!mobile"
          type="button"
          class="wb-rail-collapse-btn"
          aria-label="收起创作栏"
          title="收起创作栏"
          @click="emit('collapse')"
        >
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="m15 6-6 6 6 6" />
          </svg>
          <span>收起</span>
        </button>
        <button v-if="mobile" type="button" class="vs-icon" aria-label="关闭创作栏" @click="close"><Icon name="x" size="sm" aria-hidden="true" /></button>
      </div>
      <div class="vs-fields wb-composer-body">
        <div v-if="loading && !model" class="vs-form-skel wb-field-stack" role="status">
          <span class="sr-only">正在读取可用模型…</span>
          <div aria-hidden="true" class="vs-skel-fields">
            <span class="wb-skel wb-skel-line" />
            <span class="wb-skel vs-skel-model" />
            <span class="wb-skel wb-skel-line" />
            <span class="wb-skel vs-skel-duration" />
            <div class="wb-skel-pair"><span class="wb-skel" /><span class="wb-skel" /></div>
            <span class="wb-skel wb-skel-line" />
            <span class="wb-skel wb-skel-canvas" />
          </div>
        </div>
        <div v-else-if="loading && usingCachedCatalog && !catalogError" class="vs-hint" role="status" data-test="catalog-refreshing">正在同步最新可用模型与报价…</div>
        <div v-if="availability" class="vs-notice" role="status">
          <strong>{{ availability }}</strong><p>{{ availabilityDetail }}</p>
          <button v-if="catalogAuthError !== 401" class="vs-text" type="button" :disabled="busy || loading" @click="loadModels">重新读取模型</button>
        </div>
        <div v-if="canvasVerifying" class="vs-hint vs-canvas-status" role="status">
          <div class="vs-label-row">
            <strong>正在验证画布草稿…</strong>
            <button v-if="canReturnCanvas" type="button" class="vs-text" :disabled="busy" @click="emit('returnCanvas')">返回画布</button>
          </div>
          <p>正在核对登录账号、画布修订号、草稿内容与关联素材授权，核对完成前不可提交。</p>
        </div>
        <div v-else-if="canvasErrorBanner" class="vs-notice vs-canvas-error" role="alert">
          <strong>{{ canvasErrorTitle }}</strong>
          <p>{{ canvasErrorBanner.message }}</p>
          <div class="vs-actions">
            <button v-if="canReturnCanvas" type="button" class="vs-button" :disabled="busy" @click="emit('returnCanvas')">返回画布</button>
            <button v-if="canvasErrorBanner.retryable" type="button" class="vs-button" :disabled="busy" @click="emit('retryCanvasDraft')">重新验证</button>
            <button type="button" class="vs-text" :disabled="busy || !!heldId" @click="clearDraft">离开画布草稿</button>
          </div>
        </div>
        <div v-else-if="canvasReady && !draftCleared" class="vs-draft" role="status">
          <div>
            <strong>来自画布草稿 · 尚未提交</strong>
            <div class="vs-draft-actions">
              <button v-if="canReturnCanvas" type="button" class="vs-text" :disabled="busy" @click="emit('returnCanvas')">返回画布</button>
              <button type="button" class="vs-text" :disabled="busy || !!heldId" @click="clearDraft">清除草稿</button>
            </div>
          </div>
          <p class="vs-canvas-meta">画布「{{ canvasReady.canvasTitle }}」· {{ canvasReady.draftTitle }}（v{{ canvasReady.revision }}）</p>
          <p v-if="canvasReady.sourceSummary" class="vs-canvas-source-tag">{{ canvasReady.sourceSummary }}</p>
          <p>{{ canvasReady.hasTailFrameSource ? '已固定所选成片版本，仅在点击确认生成时本机提取真实尾帧 PNG 作为第一份图片素材，不会自动提交。' : canvasReady.hasSourceImage ? '已通过私有工作台核验并恢复关联原图，不会自动生成。请确认模型、素材用途与报价。' : '已核验画布草稿与提示词，不会自动生成。请确认模型与报价。' }}</p>
          <p v-if="canvasReady.unavailableAttempt" class="vs-error" role="alert">该草稿曾关联的私有任务已过期或授权已失效，无法继续读取旧结果。</p>
        </div>
        <div v-else-if="!canvasActive && source && !draftCleared" class="vs-draft" role="status">
          <div><strong>来自生图草稿 · 尚未提交</strong><button type="button" class="vs-text" :disabled="busy || !!heldId" @click="clearDraft">清除草稿</button></div>
          <p>已带入本人原图，不会自动生成。请确认模型、素材用途与报价。</p>
        </div>
        <fieldset v-show="!loading || model" class="vs-controls wb-field-stack" :disabled="busy || !!heldId || (loading && !model) || canvasBlocked">
          <div v-if="hasDigitalHumanModels && !externalModeTabs" class="vs-mode-block">
            <div
              class="vs-mode-tabs"
              role="tablist"
              aria-label="创作模式切换"
              data-testid="vs-composer-mode-tabs"
            >
              <button
                type="button"
                role="tab"
                class="vs-mode-tab"
                :aria-selected="!isDigitalHumanMode"
                :disabled="!standardModels.length"
                data-testid="vs-mode-tab-standard"
                @click="switchComposerMode('standard')"
              >
                <span class="vs-mode-tab-icon" aria-hidden="true">
                  <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round">
                    <rect x="2.5" y="4.25" width="15" height="11.5" rx="2.2" />
                    <path d="M8.5 7.75 12.75 10 8.5 12.25V7.75Z" fill="currentColor" stroke="none" />
                  </svg>
                </span>
                <span class="vs-mode-tab-label">常规生视频</span>
              </button>
              <button
                type="button"
                role="tab"
                class="vs-mode-tab"
                :aria-selected="isDigitalHumanMode"
                data-testid="vs-mode-tab-digital-human"
                @click="switchComposerMode('digital_human')"
              >
                <span class="vs-mode-tab-icon" aria-hidden="true">
                  <svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round">
                    <circle cx="8.5" cy="7" r="3" />
                    <path d="M3.5 15.75c.6-2.5 2.55-3.75 5-3.75s4.4 1.25 5 3.75" />
                    <path d="M14.75 6.75a3.2 3.2 0 0 1 0 4.5M16.85 5a5.6 5.6 0 0 1 0 8" />
                  </svg>
                </span>
                <span class="vs-mode-tab-label">数字人口播</span>
                <span class="vs-mode-tab-badge">{{ digitalHumanModels.length }} 档</span>
              </button>
            </div>
          </div>
          <DigitalHumanComposerSection
            v-if="isDigitalHumanMode"
            ref="digitalHumanSection"
            :models="digitalHumanModels"
            :selected-model="model"
            :size="size"
            :crop-mode="dhCropMode"
            :seconds="seconds"
            :prompt="prompt"
            :disabled="busy || !!heldId"
            :quotes-pending="quotesPending"
            :catalog-verified="catalogVerified && enabled && !catalogError"
            @select-model="chooseDigitalHumanModel"
            @update-framing="onDigitalHumanFramingChange"
            @update-seconds="onDigitalHumanSecondsChange"
            @update-prompt="prompt = $event"
          />
          <template v-else>
          <div v-if="model || models.length" class="vs-field wb-field mp-picker-root">
            <span class="vs-label-row wb-label-row"><span class="wb-label">视频模型</span></span>
            <button type="button" class="vs-model-trigger mp-trigger" :data-model-theme="activeModelTheme" aria-label="选择视频模型" aria-haspopup="dialog" :aria-expanded="Boolean(picker?.isOpen)" :title="model ? modelDisplayName(model) : undefined" @click="openModelPicker">
              <span class="vs-picker-badge mp-trigger-mark" aria-hidden="true">
                <svg :viewBox="activeModelThemeMeta.viewBox" fill="currentColor" focusable="false">
                  <path v-for="(d, pathIdx) in activeModelThemeMeta.paths" :key="pathIdx" :d="d" />
                </svg>
                <span class="mp-sr-only">{{ model ? modelDisplayName(model).slice(0, 1).toUpperCase() : 'V' }}</span>
              </span>
              <span class="vs-model-trigger-copy mp-trigger-copy">
                <span class="mp-trigger-title-row">
                  <strong :title="model ? modelDisplayName(model) : undefined">{{ model ? modelDisplayName(model) : '' }}</strong>
                  <span
                    v-if="model"
                    class="mp-info-wrap"
                    @pointerenter="onTriggerInfoEnter(model, $event)"
                    @pointerleave="onTriggerInfoLeave(model.id, $event)"
                  >
                    <span
                      role="button"
                      tabindex="0"
                      class="mp-info-btn mp-trigger-info-btn"
                      :aria-label="`查看 ${modelDisplayName(model)} 详情`"
                      :aria-expanded="!picker?.isOpen && picker?.infoId === model.id"
                      :title="`查看 ${modelDisplayName(model)} 详情`"
                      @click.stop.prevent="onTriggerInfoToggle(model, $event.currentTarget as HTMLElement | null)"
                      @keydown.enter.stop.prevent="onTriggerInfoToggle(model, $event.currentTarget as HTMLElement | null)"
                      @keydown.space.stop.prevent="onTriggerInfoToggle(model, $event.currentTarget as HTMLElement | null)"
                    >
                      <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.45" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <circle cx="8" cy="8" r="6.2" />
                        <path d="M6.4 6.2a1.7 1.7 0 0 1 3.3.55c0 1.1-1.7 1.35-1.7 2.35" />
                        <circle cx="8" cy="11.5" r="0.6" fill="currentColor" stroke="none" />
                      </svg>
                    </span>
                  </span>
                </span>
              </span>
              <span v-if="model" class="mp-trigger-price" :title="triggerPriceSub">
                <span class="mp-trigger-price-main">
                  <strong>{{ triggerUnitRate === null ? '—' : formatPoints(triggerUnitRate) }}</strong>
                  <span v-if="triggerUnitRate !== null" class="mp-trigger-price-unit">{{ isAutomatic(model) || isPerRequestVideoModel(model) ? '点/次' : triggerIsBasePlusStep ? '点起' : '点/秒' }}</span>
                </span>
                <span
                  v-if="triggerPriceTierLine"
                  class="mp-trigger-price-tier"
                  :class="{ 'is-ramp': activeQuoteCurve?.kind === 'hybrid_ramp' }"
                  data-test="vs-trigger-price-tier"
                >
                  {{ triggerPriceTierLine }}
                </span>
              </span>
              <svg class="vs-model-trigger-chevron mp-trigger-chevron" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="m6 9 6 6 6-6" /></svg>
            </button>
          </div>
          <div v-if="model && activeBounds" class="vs-field wb-field">
            <span class="vs-label-row wb-label-row">
              <span class="wb-label">生成时长</span>
              <div class="vs-duration-stepper" role="group" aria-label="微调时长">
                <button
                  type="button"
                  class="vs-stepper-btn"
                  aria-label="减少 1 秒"
                  :disabled="seconds <= activeBounds.min"
                  @click="stepDuration(-1)"
                >−</button>
                <output class="vs-stepper-val">{{ seconds }}s</output>
                <button
                  type="button"
                  class="vs-stepper-btn"
                  aria-label="增加 1 秒"
                  :disabled="seconds >= activeBounds.max"
                  @click="stepDuration(1)"
                >+</button>
              </div>
            </span>
            <div
              v-if="durationTierSummary"
              class="vs-pricing-tier-bar"
              :class="{ 'is-ramp': durationTierSummary.isRamp, 'is-active-discount': durationTierSummary.discountActive }"
              data-test="vs-pricing-tier-bar"
            >
              <span class="vs-tier-badge">{{ durationTierSummary.badge }}</span>
              <span class="vs-tier-formula">{{ durationTierSummary.formula }}</span>
              <span v-if="durationTierSummary.effectiveUnit" class="vs-tier-effective">{{ durationTierSummary.effectiveUnit }}</span>
            </div>
            <div class="vs-slider-box" :class="{ 'is-dragging': sliderActive }">
              <div class="vs-slider-shell" :style="{ '--vs-progress': `${durationProgress}%`, '--vs-progress-ratio': String(durationProgress / 100) }">
                <div class="vs-slider-bubble" aria-hidden="true">{{ seconds }}s</div>
                <div class="vs-slider-track" aria-hidden="true">
                  <div class="vs-slider-fill" />
                </div>
                <div class="vs-slider-dots" aria-hidden="true">
                  <span
                    v-for="mark in durationMarks"
                    :key="mark.value"
                    class="vs-slider-dot"
                    :class="{ 'is-passed': seconds >= mark.value, 'is-switch': mark.isSwitch }"
                    :style="{ left: `${mark.pct}%` }"
                  />
                </div>
                <input
                  v-model.number="seconds"
                  class="vs-range-glass"
                  type="range"
                  aria-label="请求时长"
                  :min="activeBounds.min"
                  :max="activeBounds.max"
                  step="1"
                  @pointerdown="sliderActive = true"
                  @pointerup="sliderActive = false"
                  @pointercancel="sliderActive = false"
                  @blur="sliderActive = false"
                />
              </div>
              <div class="vs-slider-scale" :class="{ 'has-prices': showDurationScalePrices }" aria-hidden="true">
                <button
                  v-for="mark in durationMarks"
                  :key="mark.value"
                  type="button"
                  tabindex="-1"
                  class="vs-scale-mark"
                  :class="{ 'is-active': seconds === mark.value, 'is-switch': mark.isSwitch }"
                  @click="seconds = mark.value"
                >
                  <span class="vs-scale-sec">{{ mark.value }}s<em v-if="mark.isSwitch" class="vs-scale-tag">省</em></span>
                  <span v-if="showDurationScalePrices && mark.amount !== null" class="vs-scale-price">{{ formatPoints(mark.amount) }}点</span>
                </button>
              </div>
            </div>
            <p v-if="durationNarrowedHint" class="vs-hint" role="note" data-test="vs-duration-narrowed-hint">
              {{ durationNarrowedHint }}
            </p>
          </div>
          <div v-if="model?.sizes?.length" class="vs-size-row" :class="{ 'is-single': isAspectOnlyModel }">
            <div v-if="!isAspectOnlyModel" class="vs-field wb-field">
              <span class="vs-label-row wb-label-row">
                <span class="wb-label">清晰度</span>
              </span>
              <LiquidSelect
                :model-value="activeSizeTier"
                :options="tierSelectOptions"
                ariaLabel="清晰度"
                :disabled="!hasMultipleTiers"
                @update:model-value="pickResolutionTier"
              />
            </div>
            <div class="vs-field wb-field">
              <span class="vs-label-row wb-label-row">
                <span class="wb-label">画幅比例</span>
                <small v-if="isAspectOnlyModel" class="wb-label-meta">创作意图</small>
              </span>
              <LiquidSelect
                :model-value="size"
                :options="aspectSelectOptions"
                ariaLabel="画幅比例"
                @update:model-value="onSelectAspectSize"
              />
            </div>
          </div>
          <p v-if="activeSizeTier === '4k'" class="vs-hint" role="note" data-testid="video-4k-risk-hint">
            4K 分辨率目前生成失败概率相对较高；若生成失败将自动全额退还预扣额度，不产生任何费用。
          </p>
          <div class="wb-canvas-box is-elastic vs-prompt-canvas" :class="{ 'is-expanded': promptExpanded }">
            <div class="wb-canvas-head">
              <label for="vs-prompt-textarea" class="wb-label">画面与运镜描述</label>
              <div class="wb-canvas-head-meta">
                <small class="wb-label-meta">{{ promptLimit.unit === 'chars' ? `${promptChars} / ${promptLimit.max} 字` : `${promptBytes} / ${promptLimit.max} 字节` }}</small>
                <button
                  type="button"
                  class="wb-canvas-expand-btn"
                  data-test="vs-prompt-expand-btn"
                  :aria-expanded="promptExpanded"
                  :title="promptExpanded ? '收起描述框高度' : '展开描述框高度'"
                  @click="togglePromptExpanded"
                >
                  {{ promptExpanded ? '收起' : '展开' }}
                </button>
              </div>
            </div>
            <div class="wb-canvas-body">
              <InlineStoryboardEditor
                v-if="useInlineTimecodeEditor"
                ref="inlinePromptEditor"
                v-model="prompt"
                input-id="vs-prompt-textarea"
                aria-label="画面与运动"
                placeholder="描述画面主体、镜头运动、光影节奏与氛围…"
                :disabled="busy || !!heldId"
                :invalid="tooLong"
                @focus="inlineEditorFocused = true"
                @blur="inlineEditorFocused = false"
              />
              <textarea
                v-else
                id="vs-prompt-textarea"
                ref="promptInput"
                v-model="prompt"
                :rows="promptExpanded ? 11 : 5"
                aria-label="画面与运动"
                :aria-invalid="tooLong"
                placeholder="描述画面主体、镜头运动、光影节奏与氛围…"
                @focus="plainTextareaFocused = true"
                @blur="plainTextareaFocused = false"
              />
            </div>
            <div class="wb-canvas-toolbar vs-prompt-toolbar">
              <CharacterMentionPicker
                mode="video"
                :disabled="busy || !!heldId"
                :applying="applyingCharacter"
                :active-character="activeCharacter"
                @select="onSelectCharacter"
                @clear="clearActiveCharacter"
              />
              <PromptAssistantBar
                :prompt="prompt"
                target="video"
                :disabled="busy || !!heldId"
                :has-current-image="Boolean(materials?.hasUsableMaterial)"
                :resolve-current-image="resolveComposerPrimaryImage"
                @apply-prompt="prompt = $event"
              />
            </div>
          </div>
          <div
            v-if="showCharacterFirstFrameOptIn"
            class="vs-char-optin"
            data-testid="video-character-first-frame-optin"
          >
            <span>当前模型仅支持首尾帧（未自动锁静态定妆照为首帧）</span>
            <button
              type="button"
              class="vs-text"
              :disabled="busy || !!heldId || applyingCharacter"
              @click="applyActiveCharacterAsFirstFrame"
            >
              将定妆照设为首帧
            </button>
          </div>
          <CameraPresetPicker
            :prompt="prompt"
            :disabled="busy || !!heldId"
            @update-prompt="prompt = $event"
          />
          <p v-if="tooLong" class="vs-error" role="alert">{{ promptLimit.unit === 'chars' ? `描述超过 ${promptLimit.max} 字，请缩短文字。` : `描述超过 ${promptLimit.max} 字节，请缩短文字。` }}</p>
          <VideoMaterials
            v-if="model && supportsMaterials"
            ref="materials"
            :model="model"
            :source="draftCleared ? null : source"
            :tail-frame="Boolean(canvasReady?.hasTailFrameSource && !draftCleared)"
            :canvas-source-required="canvasRequiresMedia"
            :user-id="userId"
            :disabled="busy || !!heldId"
            @choose="choose"
            @detach-canvas-draft="clearDraft"
          />
          <div v-if="hasMuseVideoModes && hasReferenceVideo" class="vs-field wb-field" data-testid="muse-video-mode-field">
            <span class="vs-label-row wb-label-row">
              <span class="wb-label">参考视频用途</span>
              <small class="wb-label-meta">Muse Video 2</small>
            </span>
            <div class="vs-tristate" role="group" aria-label="参考视频用途">
              <button type="button" class="vs-tristate-btn" :aria-pressed="museVideoMode === ''" @click="museVideoMode = ''">自动判断</button>
              <button type="button" class="vs-tristate-btn" :aria-pressed="museVideoMode === 'edit'" @click="museVideoMode = 'edit'">编辑原视频</button>
              <button type="button" class="vs-tristate-btn" :aria-pressed="museVideoMode === 'extend'" @click="museVideoMode = 'extend'">接尾帧续拍</button>
            </div>
            <p class="vs-hint">「编辑原视频」按提示词改写 @Video1（不续拍）；「接尾帧续拍」沿 @Video1 结尾无缝延展。</p>
          </div>
          <div v-else-if="model && canvasRequiresMedia" class="vs-notice" role="alert">
            <strong>当前模型不支持携带画布约定素材</strong>
            <p>该画布分支约定了固定图片/尾帧输入，纯文字模型无法按原分支提交。请切换支持参考素材的模型，或脱离画布另建独立任务。</p>
            <div class="vs-actions">
              <button type="button" class="vs-text" @click="clearDraft">脱离画布另建任务</button>
            </div>
          </div>
          <template v-if="model">
            <details v-if="hasAdvancedOptions" class="vs-channel-params" :open="advancedExpanded" @toggle="onAdvancedToggle">
              <summary class="vs-label-row wb-label-row vs-channel-params-head">
                <span class="wb-label">高级参数</span>
                <small class="wb-label-meta">{{ advancedCount > 0 ? `已设 ${advancedCount} 项` : '选填' }}</small>
              </summary>
              <div class="vs-channel-params-body">
                <div v-if="hasAudioOption || hasWatermarkOption || hasPromptExtendOption" class="vs-bool-grid">
                  <div v-if="hasAudioOption" class="vs-bool-row">
                    <span class="vs-bool-label">
                      <span>原生配音</span>
                      <small>默认开启</small>
                    </span>
                    <div class="vs-tristate" role="group" aria-label="原生配音">
                      <button type="button" class="vs-tristate-btn" :aria-pressed="audioChoice === ''" @click="audioChoice = ''">默认</button>
                      <button type="button" class="vs-tristate-btn" :aria-pressed="audioChoice === 'true'" @click="audioChoice = 'true'">开启</button>
                      <button type="button" class="vs-tristate-btn" :aria-pressed="audioChoice === 'false'" @click="audioChoice = 'false'">关闭</button>
                    </div>
                  </div>
                  <div v-if="hasWatermarkOption" class="vs-bool-row">
                    <span class="vs-bool-label">
                      <span>画面水印</span>
                      <small>默认关闭</small>
                    </span>
                    <div class="vs-tristate" role="group" aria-label="画面水印">
                      <button type="button" class="vs-tristate-btn" :aria-pressed="watermarkChoice === ''" @click="watermarkChoice = ''">默认</button>
                      <button type="button" class="vs-tristate-btn" :aria-pressed="watermarkChoice === 'true'" @click="watermarkChoice = 'true'">开启</button>
                      <button type="button" class="vs-tristate-btn" :aria-pressed="watermarkChoice === 'false'" @click="watermarkChoice = 'false'">关闭</button>
                    </div>
                  </div>
                  <div v-if="hasPromptExtendOption" class="vs-bool-row">
                    <span class="vs-bool-label">
                      <span>提示词扩展</span>
                      <small>默认开启</small>
                    </span>
                    <div class="vs-tristate" role="group" aria-label="提示词扩展">
                      <button type="button" class="vs-tristate-btn" :aria-pressed="promptExtendChoice === ''" @click="promptExtendChoice = ''">默认</button>
                      <button type="button" class="vs-tristate-btn" :aria-pressed="promptExtendChoice === 'true'" @click="promptExtendChoice = 'true'">开启</button>
                      <button type="button" class="vs-tristate-btn" :aria-pressed="promptExtendChoice === 'false'" @click="promptExtendChoice = 'false'">关闭</button>
                    </div>
                  </div>
                </div>
                <div v-if="hasSeed" class="vs-field wb-field"><span class="vs-label-row wb-label-row"><span class="wb-label">随机种子（Seed）</span><small class="wb-label-meta">0–2147483647，留空随机</small></span>
                  <div class="vs-number-row"><input v-model="seed" aria-label="随机种子" type="text" inputmode="numeric" placeholder="留空则随机" /><button type="button" class="vs-button" @click="randomSeed">随机</button></div>
                </div>
                <template v-if="model.muse_options">
                  <label class="vs-field wb-field"><span class="vs-label-row wb-label-row"><span class="wb-label">原生画布意图</span><small class="wb-label-meta">与画幅比例互斥</small></span><input v-model="nativeSize" aria-label="原生画布意图" type="text" placeholder="选填，如 1280x720" @input="onNativeSizeInput" /></label>
                  <label class="vs-field wb-field"><span class="vs-label-row wb-label-row"><span class="wb-label">画质文字意图</span><small class="wb-label-meta">选填</small></span><input v-model="resolution" aria-label="画质文字意图" type="text" placeholder="选填，不代表计费分辨率" /></label>
                  <label class="vs-field wb-field"><span class="vs-label-row wb-label-row"><span class="wb-label">原生任务等待上限</span><small class="wb-label-meta">1–{{ model.muse_options.timeout_max }} 秒，留空自动</small></span><input v-model="timeout" aria-label="原生任务等待上限" type="text" inputmode="numeric" placeholder="留空自动" /></label>
                  <label class="vs-field wb-field"><span class="vs-label-row wb-label-row"><span class="wb-label">补充描述</span><small class="wb-label-meta">{{ extraBytes }} / {{ model.muse_options.extra_max_bytes }} 字节</small></span><textarea v-model="extra" rows="3" aria-label="补充描述" placeholder="选填；补充创作意图，不保证最终全部满足" /></label>
                </template>
              </div>
            </details>
            <p v-if="hasSeed && !seedValid" class="vs-error" role="alert">请输入 0 至 2147483647 之间的整数。</p>
            <p v-if="!advancedValid" class="vs-error" role="alert">{{ advancedError }}</p>
          </template>
          </template>
        </fieldset>
      </div>
      <footer class="vs-submit wb-composer-foot">
        <div v-if="heldId" class="vs-receipt" role="status">
          <strong>{{ receiptHeading }}</strong>
          <p class="vs-hint">{{ receiptSummary }}</p>
          <code>{{ heldId }}</code>
          <div class="vs-actions">
            <button v-if="!submitting" class="vs-button" type="button" @click="emit('lookup', heldId)">查询原任务</button>
            <button v-if="canReturnCanvas" class="vs-text" type="button" @click="emit('returnCanvas')">返回画布</button>
            <button v-if="!submitting && !unconfirmed && canvasActive" class="vs-text" type="button" @click="emit('nextCanvasTake')">在此分支再生成一版</button>
            <button v-if="!submitting && !unconfirmed" class="vs-text" type="button" @click="freshDraft">另起新草稿</button>
          </div>
        </div>
        <template v-else>
          <div v-if="h3CombinationNotice" class="vs-notice vs-combo-notice" role="alert">{{ h3CombinationNotice }}</div>
          <div v-if="notice" class="vs-notice" role="alert">{{ notice }}</div>
          <div v-else-if="insufficientBalanceNotice" class="vs-notice" role="status">{{ insufficientBalanceNotice }}</div>
          <div class="vs-price" aria-live="polite">
            <span class="vs-price-label">{{ isMaxHoldVideo(model) ? '最高冻结' : '预计消耗' }}</span>
            <strong>{{ amount === null ? (quotesPending ? '核对报价中…' : '报价不可用') : `${formatPoints(amount)} 点` }}</strong>
          </div>
          <div v-if="model && catalogVerified && enabled && eligible && !catalogError && amount === null" class="vs-hint">当前所选尺寸或时长暂无有效报价，暂不能生成，请刷新后再确认。<button type="button" class="vs-text" :disabled="busy || loading" @click="loadModels">刷新报价</button></div>
          <p v-else class="vs-hint">{{ quotesPending ? '已按上次目录展开选择器；正在向服务端核对当前授权与最新报价。' : priceHint }}</p>
          <p v-if="isDigitalHumanMode && !busy && !heldId && digitalHumanValidationHint" class="vs-hint">{{ digitalHumanValidationHint }}</p>
          <button class="vs-primary" type="submit" :disabled="!canSubmit"><Icon name="play" size="sm" aria-hidden="true" />{{ phase || (isDigitalHumanMode ? '生成数字人口播' : '确认生成视频') }}</button>
        </template>
      </footer>
    </form>
  </Teleport>
  <VideoModelPicker ref="picker" :models="pickerModels" :mobile="mobile" :overlay-target="mobile ? sheet : undefined" :quote-state="pickerQuoteState" :selected-model-id="model?.id" :selected-size="size" :selected-seconds="seconds" :has-reference-video="hasReferenceVideo" @choose="requestModel" />
</template>

<script setup lang="ts">
import { formatStoryboardPrompt, hasInlineTimecodes } from '@/features/gallery/promptFormat'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import InlineStoryboardEditor from './InlineStoryboardEditor.vue'
import { useAuthStore } from '@/stores/auth'
import { creativeCanvasApi } from '@/features/creative-canvas/api'
import { getModelThemeMeta, resolveVideoModelTheme } from '@/features/studio-ui/modelThemes'
import LiquidSelect, { type LiquidSelectOption } from '@/features/studio-ui/LiquidSelect.vue'
import { isDigitalHumanVideoModel, isH3Video, observeVideoOwner, videoDurationMode, videoFrameRequestMiB, videoModelDisplayName, videoPromptLimit, videoReferenceKind, videoReferenceLimit, videoStudio, type DigitalHumanCropMode, type VideoModel, type VideoJob, type VideoReferenceKind, type VideoSubmission } from '@/features/video-studio/api'
import { generatePromptShortTitle } from '@/utils/promptTitle'
import type { pendingImage } from '@/features/video-studio/source'
import { clearCachedVideoModels, isSupportedVideoStudioModel, readCachedVideoModels, writeCachedVideoModels } from './catalogueCache'
import { formatCanvasBindError, type CanvasDraftState } from './canvasDraft'
import DigitalHumanComposerSection from './DigitalHumanComposerSection.vue'
import { canonicalDigitalHumanId, digitalHumanPricing, isNativeLongClipModel } from './digitalHumanPolicy'
import { digitalHumanDefaultSize, resolveDigitalHumanCropMode, sortDigitalHumanModels } from './digitalHumanAudio'
import {
  analyzeVideoQuoteCurve,
  firstPricedSizeForModel,
  isAutoOptimalVideoModel,
  isBasePlusSecondVideoModel,
  isCCVideoModel,
  isPerRequestVideoModel,
  pricedSecondsForSize,
  videoQuoteAmount,
  videoQuoteBaseAndStep,
  videoQuoteId,
  videoQuoteUnitRate,
} from './quote'
import VideoMaterials from './VideoMaterials.vue'
import VideoModelPicker from './VideoModelPicker.vue'
import CameraPresetPicker from './CameraPresetPicker.vue'
import PromptAssistantBar from '@/features/studio-ui/PromptAssistantBar.vue'
import CharacterMentionPicker from '@/features/character-cards/CharacterMentionPicker.vue'
import {
  mergeCharacterPrompt,
  pickCharacterImageMediaRefs,
  type CharacterWorkbenchHandoff,
} from '@/features/character-cards/handoff'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import './composer.css'

const props = withDefaults(defineProps<{
  userId: number
  source: ReturnType<typeof pendingImage>
  mobile: boolean
  collapsed?: boolean
  transitionState?: 'idle' | 'collapsing' | 'expanding'
  heldId: string
  heldStatus?: VideoJob['status']
  submitting?: boolean
  unconfirmed: boolean
  failed: boolean
  example: string
  reserve: (id: string, pendingJob?: VideoJob) => void
  canvasDraft?: CanvasDraftState
  canReturnCanvas?: boolean
  requestedMode?: 'standard' | 'digital_human' | null
  externalModeTabs?: boolean
}>(), {
  collapsed: false,
  transitionState: 'idle',
  heldStatus: undefined,
  submitting: false,
  canvasDraft: () => ({ status: 'none' }),
  canReturnCanvas: false,
  requestedMode: null,
  externalModeTabs: false,
})
const emit = defineEmits<{
  accepted: [job: VideoJob]
  rejected: [id: string]
  unconfirmed: [id: string]
  lookup: [id: string]
  newDraft: []
  nextCanvasTake: []
  clearCanvasDraft: []
  retryCanvasDraft: []
  returnCanvas: []
  canvasConflict: [message: string]
  modelsLoaded: [models: readonly VideoModel[], verified?: boolean]
  catalogFailed: []
  modeChange: [mode: 'standard' | 'digital_human']
  collapse: []
}>()
const auth = useAuthStore()
const sameOwner = () => auth.isAuthenticated && auth.user?.id === props.userId
const rail = ref<HTMLElement>()
const sheet = ref<HTMLDialogElement>()
const heading = ref<HTMLElement>()
const promptInput = ref<HTMLTextAreaElement>()
const materials = ref<InstanceType<typeof VideoMaterials>>()
const digitalHumanSection = ref<InstanceType<typeof DigitalHumanComposerSection>>()
const picker = ref<InstanceType<typeof VideoModelPicker>>()
const canvasActive = computed(() => props.canvasDraft.status !== 'none')
const canvasReady = computed(() => props.canvasDraft.status === 'ready' ? props.canvasDraft : null)
const canvasRequiresMedia = computed(() => Boolean(canvasReady.value && (canvasReady.value.hasSourceImage || canvasReady.value.hasTailFrameSource) && !draftCleared.value))
const canvasVerifying = computed(() => props.canvasDraft.status === 'verifying')
const canvasBlocked = computed(() => canvasActive.value && props.canvasDraft.status !== 'ready')
const canvasErrorBanner = computed(() => (
  props.canvasDraft.status === 'invalid' ||
  props.canvasDraft.status === 'source-unavailable' ||
  props.canvasDraft.status === 'conflict' ||
  props.canvasDraft.status === 'error'
) ? props.canvasDraft : null)
const canvasErrorTitle = computed(() => {
  const status = canvasErrorBanner.value?.status
  if (status === 'source-unavailable') return '画布来源原图不可用'
  if (status === 'conflict') return '画布版本已变更'
  if (status === 'invalid') return '画布草稿无效'
  return '无法验证画布草稿'
})
const prompt = ref(props.canvasDraft.status === 'ready' ? props.canvasDraft.prompt : (!canvasActive.value && props.source ? props.example : ''))
const draftCleared = ref(false)
const initialCachedModels = sameOwner() ? (readCachedVideoModels(props.userId) ?? []) : []
const model = shallowRef<VideoModel | null>(null)
const models = shallowRef<VideoModel[]>(initialCachedModels)
const enabled = ref(false)
const loading = ref(true)
const catalogVerified = ref(false)
const usingCachedCatalog = ref(initialCachedModels.length > 0)
const catalogError = ref(false)
const catalogAuthError = ref<0 | 401 | 403>(0)
const quotesPending = computed(() => loading.value && usingCachedCatalog.value && !catalogVerified.value && !catalogError.value)
const pickerQuoteState = computed<'verified' | 'pending' | 'unavailable'>(() => {
  if (catalogVerified.value && enabled.value && !catalogError.value) return 'verified'
  if (loading.value && !catalogError.value) return 'pending'
  return 'unavailable'
})
const digitalHumanModels = computed<VideoModel[]>(() => sortDigitalHumanModels(models.value.filter(isDigitalHumanVideoModel)))
const standardModels = computed<VideoModel[]>(() => models.value.filter(item => !isDigitalHumanVideoModel(item)))
const hasDigitalHumanModels = computed(() => digitalHumanModels.value.length > 0)
const composerMode = ref<'standard' | 'digital_human'>(
  props.requestedMode === 'digital_human' && !canvasActive.value ? 'digital_human' : 'standard'
)
const isDigitalHumanMode = computed(() => composerMode.value === 'digital_human' && hasDigitalHumanModels.value)
const dhCropMode = ref<DigitalHumanCropMode>('avatar_square')
const lastStandardModelId = ref('')
const lastDigitalHumanModelId = ref('')
const pickerModels = computed<VideoModel[]>(() => {
  const pool = standardModels.value
  return pickerQuoteState.value === 'verified'
    ? pool
    : pool.map(item => ({
        ...item,
        quotes: {},
        size_quotes: undefined,
        reference_video_size_quotes: undefined,
        official_prices: undefined,
        quote_id: '',
        reference_video_quote_id: undefined,
      }))
})
type OptionalBoolChoice = '' | 'true' | 'false'
const seconds = ref(0)
const size = ref('')
const seed = ref('')
const audioChoice = ref<OptionalBoolChoice>('')
const watermarkChoice = ref<OptionalBoolChoice>('')
const promptExtendChoice = ref<OptionalBoolChoice>('')
const nativeSize = ref('')
const resolution = ref('')
const timeout = ref('')
const extra = ref('')
const museVideoMode = ref<'' | 'edit' | 'extend'>('')
const notice = ref('')
const sliderActive = ref(false)
const phase = ref('')
const busy = computed(() => !!phase.value)
const lifetime = new AbortController()
const { signal } = lifetime
let opener: HTMLElement | undefined

const isAutomatic = (m: VideoModel | null) => !!m && videoDurationMode(m) === 'automatic'
const isWanVideo = (m: Pick<VideoModel, 'id' | 'provider'> | null) => !!m && m.provider === 'wan' && m.id === 'wan/wan3.0-video'
const isMaxHoldVideo = (m: VideoModel | null) => !!m && (isH3Video(m) || isWanVideo(m))
const receiptHeading = computed(() => {
  if (props.submitting) return '正在提交 · 等待服务端确认'
  if (props.unconfirmed) return '未收到服务端回执 · 已锁定原任务号'
  if (props.failed) return '本次生成失败'
  if (props.heldStatus === 'submitting' || props.heldStatus === 'queued' || props.heldStatus === 'running') {
    return '正在生成中 · 已锁定原任务号'
  }
  return '已提交本次创作'
})
const receiptSummary = computed(() => {
  if (props.submitting) return '请求已发出，正在等待服务端回执，请勿重复提交。右侧列表已同步显示原任务。'
  if (props.unconfirmed) return '请勿重发。只能凭原任务号核对结果；明确分类后才能新建。'
  if (props.failed) return '已查询原任务，未自动重发。'
  if (props.heldStatus === 'submitting' || props.heldStatus === 'queued' || props.heldStatus === 'running') {
    return '已收到服务端回执，列表将自动轮询权威状态；查看进度不需要再次生成。'
  }
  return '查看原任务不需要再次生成。'
})
const priceHint = computed(() => {
  const m = model.value
  if (!m) return '以当前账号的可用报价为准。'
  if (isDigitalHumanVideoModel(m)) {
    const maxSec = m.max_seconds || 180
    const { threshold, multiplier, hasSurcharge } = digitalHumanPricing(m)
    const rule = hasSurcharge
      ? `超过 ${threshold} 秒自动分段拼接，仅超出部分 ×${multiplier}`
      : isNativeLongClipModel(m.id) ? '单段直出，按秒线性计费，超过 60 秒不加价' : '按秒计费，无长片附加费'
    return `按驱动音频向上取整计费（${m.min_seconds || 5}–${maxSec} 秒；${rule}），生成成功后按确认总价结算。确认失败后退回冻结额度，待核实期间请勿重复提交。`
  }
  if (isCCVideoModel(m)) {
    const cur = parsedSizes.value.find(item => item.raw === size.value)
    const tierPrefix = cur && cur.tierKey !== 'aspect' && cur.tierKey !== 'default' ? `${cur.tierLabel} ` : ''
    const curve = activeQuoteCurve.value
    if (curve?.kind === 'base_plus_second') {
      const stepPart = curve.stepAmount !== null ? `，超出每秒 +${formatPoints(curve.stepAmount)} 点` : ''
      return `${tierPrefix}阶梯计费：${curve.minSeconds} 秒起步 ${formatPoints(curve.baseAmount)} 点${stepPart}（越长单秒越划算），生成成功后按提交前确认的总价结算；失败自动退还冻结。`
    }
    if (curve?.kind === 'hybrid_ramp') {
      return `${tierPrefix}分段阶梯：≤${curve.switchAtSeconds - 1} 秒按 ${formatPoints(curve.shortPerSecond)} 点/秒，≥${curve.switchAtSeconds} 秒起享长片优惠（${curve.switchAtSeconds} 秒 ${formatPoints(curve.switchAmount)} 点，后续每秒仅 +${formatPoints(curve.longStepAmount)} 点），生成成功后按确认总价结算；失败自动退还冻结。`
    }
    if (isBasePlusSecondVideoModel(m)) {
      return '起步价含最短时长、超出按续秒加价（越长单秒越划算），生成成功后按提交前确认的总价结算；失败自动退还冻结。'
    }
    return '按所选清晰度与秒数计费，生成成功后按提交前确认的总价结算；失败自动退还冻结。'
  }
  if (isWanVideo(m)) return '按核实的实际秒数与分辨率档位结算，多余冻结将释放。'
  if (isH3Video(m)) return '按核实的秒数结算，多余冻结将释放。'
  if (m.id === 'kling-video-v3') return '生成成功后按提交前确认的报价结算。图生画幅以成片为准。'
  if (m.id === 'muse-video') {
    if (isPerRequestVideoModel(m)) {
      return '按次计费（选择 4–30 秒同价），完成时按提交前确认的单次价结算；最终成片时长以实际输出为准，失败自动退还冻结。'
    }
    if (!isAutomatic(m)) {
      return '按所选秒数计费（4–30 秒），完成时按提交前确认的价格结算；最终成片时长以实际输出为准，失败自动退还冻结。'
    }
  }
  if (isAutomatic(m)) {
    if (amount.value !== null && Number.isSafeInteger(m.default_seconds) && m.default_seconds > 0) {
      return `按默认档报价（固定 ${m.default_seconds} 个计费秒），完成时结算；成片时长由渠道决定，不按播放时长补扣。`
    }
    return '按默认档报价，完成时结算；成片时长由渠道决定，不按播放时长补扣。'
  }
  return '按默认档报价，完成时结算；最终时长与画幅以成片为准。'
})
function durationBounds(m: VideoModel): { min: number; max: number } | null {
  if (isAutomatic(m)) return null
  let min = m.min_seconds
  let max = m.max_seconds
  if (m.id === 'minimax/h3-fast') { min = Math.max(5, min); max = Math.min(14, max) }
  else if (m.id === 'minimax/h3') { min = Math.max(4, min); max = Math.min(15, max) }
  return max >= min ? { min, max } : null
}
function secondsOptions(m: VideoModel) {
  const bounds = durationBounds(m)
  if (!bounds) return []
  return Array.from({ length: bounds.max - bounds.min + 1 }, (_, i) => bounds.min + i)
}

const rawBounds = computed(() => model.value ? durationBounds(model.value) : null)
const pricedBounds = computed(() => {
  const m = model.value
  const raw = rawBounds.value
  if (!m || !raw || !catalogVerified.value || !isCCVideoModel(m)) return null
  const priced = pricedSecondsForSize(m, size.value, hasReferenceVideo.value)
    .filter(s => s >= raw.min && s <= raw.max)
  if (!priced.length) return null
  const min = priced[0]
  const max = priced[priced.length - 1]
  return { min, max, narrowed: min > raw.min || max < raw.max, priced }
})
const activeBounds = computed(() => {
  if (pricedBounds.value) return { min: pricedBounds.value.min, max: pricedBounds.value.max }
  return rawBounds.value
})
const durationNarrowedHint = computed(() => {
  const pb = pricedBounds.value
  if (!pb || !pb.narrowed) return ''
  return pb.min === pb.max
    ? `当前清晰度受上游通道限制，暂仅支持 ${pb.min} 秒。`
    : `当前清晰度受上游通道限制，暂仅支持 ${pb.min}–${pb.max} 秒。`
})
watch(pricedBounds, (pb) => {
  if (!pb || !pb.priced.length) return
  if (!pb.priced.includes(seconds.value)) {
    seconds.value = pb.priced.reduce(
      (best, cur) => (Math.abs(cur - seconds.value) < Math.abs(best - seconds.value) ? cur : best),
      pb.priced[0],
    )
  }
})
const eligible = computed(() => models.value.some(m => m.id === model.value?.id))
const availability = computed(() =>
  catalogAuthError.value === 401
    ? '登录已失效，请重新登录'
    : catalogAuthError.value === 403
      ? '暂无视频工作台访问权限'
      : catalogError.value
        ? '暂时无法读取模型'
        : loading.value && !catalogVerified.value
          ? ''
          : !enabled.value
            ? '新建视频已暂停'
            : !models.value.length
              ? '暂无可用的视频模型'
              : !eligible.value
                ? '所选模型暂不可用，请重新选择'
                : '',
)
const availabilityDetail = computed(() =>
  catalogAuthError.value === 401
    ? '登录状态已失效，已清除本地目录缓存，不会自动重发。'
    : catalogAuthError.value === 403
      ? '当前账号暂无视频权限或权限已变更，已清除本地目录缓存，不会自动重发。'
      : catalogError.value
        ? '未取得有效报价，暂不能生成。'
        : '已有视频仍可查看。需要开通视频权限时，请联系管理员。',
)
const hasSeed = computed(() => !!model.value?.supports_seed)
const hasAudioOption = computed(() => model.value?.supports_audio === true)
const hasWatermarkOption = computed(() => model.value?.supports_watermark === true)
const hasPromptExtendOption = computed(() => model.value?.supports_prompt_extend === true)
const hasMuseVideoModes = computed(() => Boolean(model.value?.muse_options?.video_modes?.length))
const hasAdvancedOptions = computed(() =>
  hasSeed.value || hasAudioOption.value || hasWatermarkOption.value || hasPromptExtendOption.value || !!model.value?.muse_options,
)
const supportsMaterials = computed(() => !!model.value && (model.value.supports_frames || videoReferenceLimit(model.value) > 0))
const rawSeed = computed(() => String(seed.value ?? '').trim())
const rawTimeout = computed(() => String(timeout.value ?? '').trim())
const seedValid = computed(() => !hasSeed.value || rawSeed.value === '' || (/^\d+$/.test(rawSeed.value) && Number(rawSeed.value) <= 2147483647))
const bytes = (value: string) => new TextEncoder().encode(value).byteLength
const promptTrimmed = computed(() => prompt.value.trim())
const promptBytes = computed(() => bytes(promptTrimmed.value))
const promptChars = computed(() => [...promptTrimmed.value].length)
const promptLimit = computed(() => videoPromptLimit(model.value))
const extraBytes = computed(() => bytes(extra.value))
const tooLong = computed(() =>
  promptLimit.value.unit === 'chars'
    ? promptChars.value > promptLimit.value.max || promptBytes.value > promptLimit.value.maxBytes
    : promptBytes.value > promptLimit.value.max,
)
const advancedError = computed(() => {
  const options = model.value?.muse_options
  if (!options) return ''
  if (bytes(nativeSize.value) > options.native_size_max_bytes) return `原生画布意图不能超过 ${options.native_size_max_bytes} 字节。`
  if (bytes(resolution.value) > options.resolution_max_bytes) return `画质文字意图不能超过 ${options.resolution_max_bytes} 字节。`
  if (extraBytes.value > options.extra_max_bytes) return `补充描述不能超过 ${options.extra_max_bytes} 字节。`
  if (rawTimeout.value !== '' && (!/^\d+$/.test(rawTimeout.value) || Number(rawTimeout.value) < 1 || Number(rawTimeout.value) > options.timeout_max)) {
    return `任务等待上限须为 1–${options.timeout_max} 秒的整数，留空自动。`
  }
  if (nativeSize.value.trim() && size.value) return '原生画布意图与画幅比例只能选择一项。'
  return ''
})
const advancedValid = computed(() => !advancedError.value)
const advancedToggled = ref(false)
const advancedCount = computed(() => [
  rawSeed.value,
  hasAudioOption.value ? audioChoice.value : '',
  hasWatermarkOption.value ? watermarkChoice.value : '',
  hasPromptExtendOption.value ? promptExtendChoice.value : '',
  nativeSize.value.trim(),
  resolution.value.trim(),
  rawTimeout.value,
  extra.value.trim(),
].filter(Boolean).length)
const advancedExpanded = computed(() => advancedToggled.value || advancedCount.value > 0 || !seedValid.value || !advancedValid.value)
function onAdvancedToggle(event: Event) {
  advancedToggled.value = (event.currentTarget as HTMLDetailsElement).open
}
const pointsFormat = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 4 })
const formatPoints = (value: number) => pointsFormat.format(value)
const hasReferenceVideo = computed(() => Boolean(supportsMaterials.value && materials.value?.hasReferenceVideo))
watch(hasReferenceVideo, (has) => {
  if (!has && museVideoMode.value) museVideoMode.value = ''
})
const quoteSeconds = (m: VideoModel | null) => !m ? 0 : isAutomatic(m) ? m.default_seconds : seconds.value
const quoteAmount = (m: VideoModel | null, s: number, selectedSize = size.value, refVideo = hasReferenceVideo.value) =>
  videoQuoteAmount(m, selectedSize, s, refVideo)
const amount = computed(() => catalogVerified.value && enabled.value && eligible.value && !catalogError.value ? quoteAmount(model.value, quoteSeconds(model.value)) : null)
const activeQuoteCurve = computed(() => {
  const m = model.value
  if (!m || !catalogVerified.value || !enabled.value || !eligible.value || catalogError.value) return null
  return analyzeVideoQuoteCurve(m, size.value, hasReferenceVideo.value)
})
const triggerBaseAndStep = computed(() => {
  const m = model.value
  if (!m || !catalogVerified.value || !enabled.value || !eligible.value || catalogError.value || !isBasePlusSecondVideoModel(m)) return null
  return videoQuoteBaseAndStep(m, size.value, hasReferenceVideo.value)
})
const triggerIsBasePlusStep = computed(() => Boolean(activeQuoteCurve.value?.kind === 'base_plus_second' || triggerBaseAndStep.value))
const triggerUnitRate = computed(() => {
  const m = model.value
  if (!m || !catalogVerified.value || !enabled.value || !eligible.value || catalogError.value) return null
  const curve = activeQuoteCurve.value
  if (curve?.kind === 'base_plus_second') return curve.baseAmount
  if (curve?.kind === 'hybrid_ramp') return curve.shortPerSecond
  if (curve?.kind === 'per_request') return curve.amount
  if (triggerBaseAndStep.value) return triggerBaseAndStep.value.baseAmount
  return videoQuoteUnitRate(m, size.value, isAutomatic(m) ? m.default_seconds : seconds.value, hasReferenceVideo.value)
})
const triggerPriceTierLine = computed(() => {
  const curve = activeQuoteCurve.value
  if (!curve) return ''
  if (curve.kind === 'base_plus_second') {
    return curve.stepAmount !== null
      ? `含${curve.minSeconds}s · +${formatPoints(curve.stepAmount)}/s`
      : `含${curve.minSeconds}s起步`
  }
  if (curve.kind === 'hybrid_ramp') {
    return `≥${curve.switchAtSeconds}s起 +${formatPoints(curve.longStepAmount)}/s`
  }
  return ''
})
const durationTierSummary = computed(() => {
  const curve = activeQuoteCurve.value
  if (!curve) return null
  if (curve.kind === 'base_plus_second') {
    const stepText = curve.stepAmount !== null ? `，续秒 +${formatPoints(curve.stepAmount)}/秒` : ''
    const effective = amount.value !== null && seconds.value > 0
      ? `折合 ${formatPoints(Number((amount.value / seconds.value).toFixed(3)))}/秒`
      : ''
    return {
      isRamp: false,
      discountActive: false,
      badge: '阶梯价',
      formula: `${curve.minSeconds}s 起步 ${formatPoints(curve.baseAmount)} 点${stepText}`,
      effectiveUnit: effective,
    }
  }
  if (curve.kind === 'hybrid_ramp') {
    const discountActive = seconds.value >= curve.switchAtSeconds
    const effective = discountActive && amount.value !== null && seconds.value > 0
      ? `折合 ${formatPoints(Number((amount.value / seconds.value).toFixed(3)))}/秒`
      : ''
    return {
      isRamp: true,
      discountActive,
      badge: discountActive ? '已享长片价' : '长片优惠',
      formula: `≤${curve.switchAtSeconds - 1}s ${formatPoints(curve.shortPerSecond)}/秒 · ≥${curve.switchAtSeconds}s起续秒 +${formatPoints(curve.longStepAmount)}/秒`,
      effectiveUnit: effective,
    }
  }
  return null
})
const showDurationScalePrices = computed(() => Boolean(durationTierSummary.value))
const triggerPriceSub = computed(() => {
  const m = model.value
  if (!m) return ''
  if (pickerQuoteState.value === 'pending') return '正在核对最新报价'
  if (pickerQuoteState.value === 'unavailable') return '暂时无法核对报价'
  if (triggerUnitRate.value === null) return '当前档位暂无报价'
  if (isAutomatic(m)) return '按次计费'
  if (isPerRequestVideoModel(m)) return '按次计费（4–30s 同价）'
  const cur = parsedSizes.value.find(item => item.raw === size.value)
  const tierPrefix = cur && cur.tierKey !== 'aspect' && cur.tierKey !== 'default' ? `${cur.tierLabel} · ` : ''
  const curve = activeQuoteCurve.value
  if (curve?.kind === 'base_plus_second') {
    const stepText = curve.stepAmount !== null ? ` + 续秒 ${formatPoints(curve.stepAmount)} 点/秒` : ''
    return `${tierPrefix}起步 ${formatPoints(curve.baseAmount)} 点（含 ${curve.minSeconds} 秒）${stepText}`
  }
  if (curve?.kind === 'hybrid_ramp') {
    return `${tierPrefix}≤${curve.switchAtSeconds - 1}秒 ${formatPoints(curve.shortPerSecond)}点/秒 · ≥${curve.switchAtSeconds}秒起续秒 +${formatPoints(curve.longStepAmount)}点/秒`
  }
  if (triggerBaseAndStep.value) {
    const pair = triggerBaseAndStep.value
    const stepText = pair.stepAmount !== null ? ` + 续秒 ${formatPoints(pair.stepAmount)} 点/秒` : ''
    return `${tierPrefix}起步 ${formatPoints(pair.baseAmount)} 点（含 ${pair.minSeconds} 秒）${stepText}`
  }
  if (isAutoOptimalVideoModel(m)) {
    return cur && cur.tierKey !== 'aspect' && cur.tierKey !== 'default' ? `${cur.tierLabel} · 自动择优` : '自动择优'
  }
  if (cur && cur.tierKey !== 'aspect' && cur.tierKey !== 'default') return cur.tierLabel
  return '按秒计费'
})
const insufficientBalanceNotice = computed(() => {
  const bal = (auth.user as { balance?: unknown } | null)?.balance
  if (typeof bal !== 'number' || !Number.isFinite(bal) || amount.value === null) return ''
  const label = isMaxHoldVideo(model.value) ? '最高冻结' : '预计消耗'
  return bal < amount.value ? `当前可用余额（${formatPoints(bal)} 点）低于本次${label}（${formatPoints(amount.value)} 点），请先补充额度后再提交。` : ''
})
const hasUsableMaterials = computed(() => Boolean(supportsMaterials.value && materials.value?.hasUsableMaterial))
const h3TextSizeDurationBlocked = computed(() =>
  !availability.value &&
  model.value?.id === 'minimax/h3' &&
  !isAutomatic(model.value) &&
  seconds.value === 4 &&
  size.value.trim().toLowerCase() === '1344x768' &&
  !hasUsableMaterials.value,
)
const h3CombinationNotice = computed(() =>
  h3TextSizeDurationBlocked.value
    ? '标准 H3 不能用「4 秒 + 1344 × 768 + 纯文本」生成。要保留当前画幅和纯文本，请选 5 秒或更长；要保留 4 秒，可添加首帧或参考素材，或从当前目录另选画幅。修改后请重新确认报价。'
    : '',
)
const digitalHumanValidationHint = computed(() =>
  isDigitalHumanMode.value ? (digitalHumanSection.value?.validationMessage || '') : '',
)
const canSubmit = computed(() => {
  if (props.heldId || busy.value || loading.value || !catalogVerified.value || canvasBlocked.value || Boolean(insufficientBalanceNotice.value) || amount.value === null) {
    return false
  }
  if (isDigitalHumanMode.value) {
    return Boolean(model.value && isDigitalHumanVideoModel(model.value) && digitalHumanSection.value?.ready)
  }
  return !h3TextSizeDurationBlocked.value && !!prompt.value.trim() && !tooLong.value && seedValid.value && advancedValid.value && (!canvasRequiresMedia.value || (supportsMaterials.value && Boolean(materials.value?.canvasSourceIntact))) && (!supportsMaterials.value || Boolean(materials.value?.ready))
})

const modelDisplayName = (m: VideoModel) => videoModelDisplayName(m)
const activeModelTheme = computed(() =>
  model.value ? resolveVideoModelTheme(model.value.provider, model.value.id) : 'neutral',
)
const activeModelThemeMeta = computed(() => getModelThemeMeta(activeModelTheme.value))
function onTriggerInfoEnter(target: VideoModel, event: PointerEvent) {
  if (event.pointerType !== 'mouse') return
  const anchor = (event.currentTarget as HTMLElement | null)?.querySelector<HTMLElement>('.mp-trigger-info-btn') ?? (event.currentTarget as HTMLElement | null)
  picker.value?.hoverInfo(target, anchor)
}
function onTriggerInfoLeave(id: string, event: PointerEvent) {
  if (event.pointerType !== 'mouse') return
  picker.value?.leaveInfo(id, event.relatedTarget)
}
function onTriggerInfoToggle(target: VideoModel, anchor: HTMLElement | null) {
  picker.value?.toggleInfo(target, anchor)
}
const durationProgress = computed(() => {
  const b = activeBounds.value
  if (!b || b.max <= b.min) return 0
  return Math.max(0, Math.min(100, ((seconds.value - b.min) / (b.max - b.min)) * 100))
})
const durationMarks = computed(() => {
  const b = activeBounds.value
  if (!b) return [] as Array<{ value: number; pct: number; amount: number | null; isSwitch: boolean }>
  const span = Math.max(1, b.max - b.min)
  const mid = Math.round((b.min + b.max) / 2)
  const curve = activeQuoteCurve.value
  const switchSec = curve?.kind === 'hybrid_ramp' && curve.switchAtSeconds > b.min && curve.switchAtSeconds < b.max
    ? curve.switchAtSeconds
    : null
  let raw: number[]
  if (switchSec !== null) {
    raw = [b.min, switchSec, b.max]
    const leftGap = switchSec - b.min
    const rightGap = b.max - switchSec
    if (leftGap >= rightGap && leftGap >= 8) {
      raw.push(Math.round((b.min + switchSec) / 2))
    } else if (rightGap > leftGap && rightGap >= 8) {
      raw.push(Math.round((switchSec + b.max) / 2))
    }
  } else {
    raw = b.max >= 40
      ? [b.min, 15, 30, b.max]
      : b.max >= 20
        ? [b.min, Math.min(10, mid), mid, b.max]
        : [b.min, mid, b.max]
  }
  const unique = [...new Set(raw.filter(n => n >= b.min && n <= b.max))].sort((a, z) => a - z)
  const verified = catalogVerified.value && enabled.value && eligible.value && !catalogError.value
  return unique.map(value => ({
    value,
    pct: ((value - b.min) / span) * 100,
    amount: verified ? quoteAmount(model.value, value) : null,
    isSwitch: switchSec !== null && value === switchSec,
  }))
})
function stepDuration(delta: number) {
  const b = activeBounds.value
  if (!b) return
  seconds.value = Math.max(b.min, Math.min(b.max, seconds.value + delta))
}

interface ParsedSizeOption {
  readonly raw: string
  readonly tierKey: string
  readonly tierLabel: string
  readonly ratio: string
  readonly label: string
}

const ratioHints: Readonly<Record<string, string>> = {
  '16:9': '横屏',
  '9:16': '竖屏',
  '1:1': '方形',
  '4:3': '标准横屏',
  '3:4': '标准竖屏',
  '21:9': '电影宽屏',
}

const tierHints: Readonly<Record<string, string>> = {
  '480p': '标清 · 快速',
  '720p': '高清',
  '1080p': '超清',
  '4k': '4K 极清 · 失败不扣费',
}

function parseVideoSizeOption(raw: string): ParsedSizeOption {
  if (raw.includes(':')) {
    return { raw, tierKey: 'aspect', tierLabel: '画幅', ratio: raw, label: raw }
  }
  const m = raw.match(/^(\d+)\s*[x×*]\s*(\d+)$/i)
  if (!m) return { raw, tierKey: 'default', tierLabel: '默认', ratio: '16:9', label: raw }
  const w = Number(m[1])
  const h = Number(m[2])
  const shortSide = Math.min(w, h)
  const tierKey = shortSide >= 2000 ? '4k' : shortSide >= 1000 ? '1080p' : shortSide >= 670 ? '720p' : '480p'
  const tierLabel = tierKey.toUpperCase()
  const r = w / h
  let ratio = `${w}:${h}`
  if (Math.abs(r - 1) < 0.06) ratio = '1:1'
  else if (Math.abs(r - 16 / 9) < 0.12) ratio = '16:9'
  else if (Math.abs(r - 9 / 16) < 0.06) ratio = '9:16'
  else if (Math.abs(r - 4 / 3) < 0.08) ratio = '4:3'
  else if (Math.abs(r - 3 / 4) < 0.08) ratio = '3:4'
  else if (Math.abs(r - 21 / 9) < 0.2) ratio = '21:9'
  return { raw, tierKey, tierLabel, ratio, label: ratio }
}

const parsedSizes = computed(() => (model.value?.sizes || []).map(parseVideoSizeOption))
const isAspectOnlyModel = computed(() => parsedSizes.value.length > 0 && parsedSizes.value.every(item => item.tierKey === 'aspect'))
const sizeTiers = computed(() => {
  const order = ['480p', '720p', '1080p', '4k', 'aspect', 'default']
  const seen = new Map<string, string>()
  for (const item of parsedSizes.value) {
    if (!seen.has(item.tierKey)) seen.set(item.tierKey, item.tierLabel)
  }
  return [...seen.entries()]
    .sort((a, b) => order.indexOf(a[0]) - order.indexOf(b[0]))
    .map(([key, label]) => ({ key, label }))
})
const hasMultipleTiers = computed(() => sizeTiers.value.length > 1)
const preferredTier = ref('720p')
const activeSizeTier = computed(() => {
  const cur = parsedSizes.value.find(item => item.raw === size.value)
  if (cur) return cur.tierKey
  if (sizeTiers.value.some(t => t.key === preferredTier.value)) return preferredTier.value
  return sizeTiers.value[0]?.key || '720p'
})
const visibleAspectOptions = computed(() =>
  hasMultipleTiers.value
    ? parsedSizes.value.filter(item => item.tierKey === activeSizeTier.value)
    : parsedSizes.value,
)
const tierSelectOptions = computed<LiquidSelectOption[]>(() =>
  sizeTiers.value.map(tier => ({
    value: tier.key,
    label: tier.label,
    meta: hasMultipleTiers.value ? (tierHints[tier.key] || '') : '唯一档位',
  })),
)
const aspectSelectOptions = computed<LiquidSelectOption[]>(() => [
  { value: '', label: '自动', meta: '按素材或默认' },
  ...visibleAspectOptions.value.map(item => {
    const hint = ratioHints[item.ratio] || ''
    const px = item.raw.includes(':') ? '' : item.raw.replace(/x/i, '×')
    return {
      value: item.raw,
      label: hint ? `${item.label} ${hint}` : item.label,
      meta: px || undefined,
    }
  }),
])
function pickResolutionTier(tierKey: string) {
  preferredTier.value = tierKey
  const cur = parsedSizes.value.find(item => item.raw === size.value)
  const inTier = parsedSizes.value.filter(item => item.tierKey === tierKey)
  const matched = (cur && inTier.find(item => item.ratio === cur.ratio)) || inTier[0]
  if (matched) pickSize(matched.raw)
}
function onSelectAspectSize(value: string) {
  if (!value) pickAutoSize()
  else pickSize(value)
}

function hasQuoteTable(target: VideoModel | null | undefined): boolean {
  if (!target) return false
  return (
    Object.keys(target.quotes || {}).length > 0 ||
    Object.keys(target.size_quotes || {}).length > 0 ||
    Object.keys(target.reference_video_size_quotes || {}).length > 0
  )
}

function choose(m: VideoModel) {
  const previous = model.value
  const different = previous?.id !== m.id
  const needsInitialHeal = !previous || different || !hasQuoteTable(previous)
  model.value = m
  if (isAutomatic(m)) {
    seconds.value = 0
  } else {
    const options = secondsOptions(m)
    if (!options.includes(seconds.value)) {
      seconds.value = options.includes(m.default_seconds) ? m.default_seconds : options[0] || 0
    }
  }
  if (!m.muse_options) {
    nativeSize.value = ''; resolution.value = ''; timeout.value = ''; extra.value = ''; museVideoMode.value = ''
  } else if (!m.muse_options.video_modes?.length) {
    museVideoMode.value = ''
  }
  const defaultSizeForModel = (target: VideoModel) => {
    if (isCCVideoModel(target)) {
      const priced = firstPricedSizeForModel(target, hasReferenceVideo.value)
      if (priced) return priced
      if (target.sizes?.includes('1280x720')) return '1280x720'
    }
    return target.sizes?.[0] || ''
  }
  if (needsInitialHeal) {
    if (!m.sizes?.includes(size.value) || (isCCVideoModel(m) && !pricedSecondsForSize(m, size.value, hasReferenceVideo.value).length)) {
      size.value = defaultSizeForModel(m)
    }
  } else if (size.value && !m.sizes?.includes(size.value)) {
    size.value = defaultSizeForModel(m)
  }
  if (needsInitialHeal && isCCVideoModel(m) && !isAutomatic(m)) {
    const pricedSecs = pricedSecondsForSize(m, size.value, hasReferenceVideo.value)
    if (pricedSecs.length && !pricedSecs.includes(seconds.value)) {
      seconds.value = pricedSecs.includes(m.default_seconds)
        ? m.default_seconds
        : pricedSecs.reduce((best, cur) => (Math.abs(cur - seconds.value) < Math.abs(best - seconds.value) ? cur : best), pricedSecs[0])
    }
  }
  if (!m.supports_seed) seed.value = ''
  if (m.supports_audio !== true) audioChoice.value = ''
  if (m.supports_watermark !== true) watermarkChoice.value = ''
  if (m.supports_prompt_extend !== true) promptExtendChoice.value = ''
  if (isDigitalHumanVideoModel(m)) {
    lastDigitalHumanModelId.value = m.id
    dhCropMode.value = resolveDigitalHumanCropMode(m, size.value)
  } else {
    lastStandardModelId.value = m.id
  }
  if (different) notice.value = ''
}
function chooseDigitalHumanModel(target: VideoModel) {
  const previousSize = size.value
  const previousCrop = dhCropMode.value
  choose(target)
  const preferredDefault = digitalHumanDefaultSize(target)
  const effectiveSize = previousSize && target.sizes?.includes(previousSize)
    ? previousSize
    : preferredDefault
  size.value = effectiveSize
  dhCropMode.value = resolveDigitalHumanCropMode(target, effectiveSize, previousCrop === 'avatar_square')
}
function onDigitalHumanFramingChange(payload: { size: string; cropMode: DigitalHumanCropMode }) {
  size.value = payload.size
  dhCropMode.value = payload.cropMode
}
function onDigitalHumanSecondsChange(nextSeconds: number) {
  seconds.value = nextSeconds
}
function switchComposerMode(next: 'standard' | 'digital_human') {
  if (next === 'digital_human') {
    if (!digitalHumanModels.value.length) return
    composerMode.value = 'digital_human'
    const preferred =
      digitalHumanModels.value.find(item => item.id === lastDigitalHumanModelId.value) ||
      digitalHumanModels.value.find(item => item.recommended || canonicalDigitalHumanId(item.id) === 'pulse') ||
      digitalHumanModels.value[0]
    if (preferred) chooseDigitalHumanModel(preferred)
    return
  }
  if (!standardModels.value.length) return
  composerMode.value = 'standard'
  const preferred =
    standardModels.value.find(item => item.id === lastStandardModelId.value) ||
    standardModels.value[0]
  if (preferred) choose(preferred)
}
function requestModel(target: VideoModel) {
  if (materials.value) {
    materials.value.chooseModel(target)
    return
  }
  choose(target)
}
function openModelPicker(event: MouseEvent) { if (model.value) picker.value?.open(model.value, event.currentTarget as HTMLElement) }
function pickAutoSize() { size.value = ''; nativeSize.value = '' }
function pickSize(value: string) {
  size.value = value
  if (value) nativeSize.value = ''
  if (model.value && isCCVideoModel(model.value) && !isAutomatic(model.value)) {
    const pricedSecs = pricedSecondsForSize(model.value, value, hasReferenceVideo.value)
    if (pricedSecs.length && !pricedSecs.includes(seconds.value)) {
      seconds.value = pricedSecs.reduce(
        (best, cur) => (Math.abs(cur - seconds.value) < Math.abs(best - seconds.value) ? cur : best),
        pricedSecs[0],
      )
    }
  }
}
function onNativeSizeInput() { if (nativeSize.value.trim()) size.value = '' }
function randomSeed() {
  const values = new Uint32Array(1); crypto.getRandomValues(values)
  seed.value = String(values[0] % 2147483648)
}
let catalogVersion = 0
let lastCatalogCheckAt = 0
let modelsController: AbortController | undefined

function clearCatalogState(authStatus: 0 | 401 | 403 = 0) {
  clearCachedVideoModels(props.userId)
  picker.value?.close()
  models.value = []
  model.value = null
  enabled.value = false
  usingCachedCatalog.value = false
  catalogVerified.value = false
  catalogAuthError.value = authStatus
  emit('modelsLoaded', [])
}

function directory(result: Awaited<ReturnType<typeof videoStudio.models>>) {
  enabled.value = result.enabled
  models.value = (result.items || []).filter(isSupportedVideoStudioModel).map(item => ({
    ...item,
    registry_revision_id: item.registry_revision_id || result.registry_revision_id,
    max_references: videoReferenceLimit(item),
  }))
  catalogVerified.value = true
  usingCachedCatalog.value = false
  catalogError.value = false
  catalogAuthError.value = 0
  lastCatalogCheckAt = Date.now()
  if (result.enabled && models.value.length > 0) writeCachedVideoModels(props.userId, models.value)
  else clearCachedVideoModels(props.userId)
  emit('modelsLoaded', models.value, true)
  if (props.requestedMode === 'digital_human' && digitalHumanModels.value.length > 0 && !canvasActive.value) {
    composerMode.value = 'digital_human'
  } else if (props.requestedMode === 'standard' && standardModels.value.length > 0 && !canvasActive.value) {
    composerMode.value = 'standard'
  } else if (!standardModels.value.length && digitalHumanModels.value.length > 0) {
    composerMode.value = 'digital_human'
  } else if (!digitalHumanModels.value.length && composerMode.value === 'digital_human') {
    composerMode.value = 'standard'
  }
  const activePool = composerMode.value === 'digital_human' ? digitalHumanModels.value : standardModels.value
  const selected =
    (model.value ? activePool.find(m => m.id === model.value?.id) : undefined) ||
    (composerMode.value === 'digital_human'
      ? activePool.find(m => m.recommended || canonicalDigitalHumanId(m.id) === 'pulse')
      : undefined) ||
    activePool[0] ||
    models.value[0]
  if (selected) {
    if (isDigitalHumanVideoModel(selected)) chooseDigitalHumanModel(selected)
    else choose(selected)
  }
}

async function loadModels() {
  if (signal.aborted) return
  if (!sameOwner()) {
    clearCatalogState(401)
    catalogError.value = true
    loading.value = false
    return
  }
  const version = ++catalogVersion
  modelsController?.abort()
  const controller = new AbortController()
  modelsController = controller
  const onLifetimeAbort = () => controller.abort(signal.reason)
  signal.addEventListener('abort', onLifetimeAbort, { once: true })
  loading.value = true
  try {
    const result = await videoStudio.models(controller.signal)
    if (signal.aborted || controller.signal.aborted || version !== catalogVersion) return
    if (!sameOwner()) {
      clearCatalogState(401)
      catalogError.value = true
      return
    }
    directory(result)
  } catch (error) {
    if (signal.aborted || controller.signal.aborted || version !== catalogVersion) return
    const { status } = errorInfo(error)
    if (status === 401 || status === 403) {
      clearCatalogState(status)
      catalogError.value = true
    } else {
      catalogError.value = true
      catalogVerified.value = false
      catalogAuthError.value = 0
      emit('catalogFailed')
    }
  } finally {
    signal.removeEventListener('abort', onLifetimeAbort)
    if (modelsController === controller) modelsController = undefined
    if (!signal.aborted && version === catalogVersion) loading.value = false
  }
}

if (initialCachedModels.length > 0) {
  const preferDH = props.requestedMode === 'digital_human' && !canvasActive.value
  const initialDH = preferDH
    ? initialCachedModels.find(m => isDigitalHumanVideoModel(m) && (m.recommended || canonicalDigitalHumanId(m.id) === 'pulse')) ||
      initialCachedModels.find(isDigitalHumanVideoModel)
    : undefined
  const initialStandard = initialCachedModels.find(m => !isDigitalHumanVideoModel(m))
  const initialSelected = initialDH || initialStandard || initialCachedModels[0]
  if (isDigitalHumanVideoModel(initialSelected)) {
    composerMode.value = 'digital_human'
    chooseDigitalHumanModel(initialSelected)
  } else {
    choose(initialSelected)
  }
  emit('modelsLoaded', initialCachedModels)
}
watch(
  () => props.requestedMode,
  (next) => {
    if (!next || canvasActive.value) return
    if (next === composerMode.value) return
    switchComposerMode(next)
  }
)
function snapshot(m: VideoModel) {
  const qSec = quoteSeconds(m)
  const refVideo = hasReferenceVideo.value
  return JSON.stringify([
    m.id, videoQuoteId(m, refVideo), refVideo, m.currency, videoDurationMode(m), quoteAmount(m, qSec, size.value, refVideo), qSec, size.value,
    m.supports_frames, m.supports_seed, m.supports_audio === true, m.supports_watermark === true, m.supports_prompt_extend === true,
    m.max_references, m.reference_kinds || null, m.muse_options || null,
    m.registry_revision_id, m.supports_media, m.frame_ref_exclusive, m.supports_combined_frames_and_references,
    m.max_reference_images, m.max_reference_audios, m.max_reference_videos, m.max_prompt_chars,
    rawSeed.value, audioChoice.value, watermarkChoice.value, promptExtendChoice.value,
    nativeSize.value.trim(), resolution.value.trim(), rawTimeout.value, extra.value.trim(), museVideoMode.value,
    composerMode.value, dhCropMode.value,
  ])
}
function errorInfo(error: unknown) {
  const e = error as { status?: number; response?: { status?: number; data?: { message?: string } }; message?: string; code?: string; reason?: string } | null
  return { status: e?.status || e?.response?.status || 0, message: e?.response?.data?.message || e?.message || '', code: e?.reason || e?.code || '' }
}
async function submit() {
  if (!sameOwner() || !canSubmit.value || !model.value) return
  if (isDigitalHumanMode.value) {
    if (!digitalHumanSection.value) return
  } else if (supportsMaterials.value && !materials.value) {
    return
  }
  const activeCanvas = !isDigitalHumanMode.value && canvasReady.value && !draftCleared.value ? canvasReady.value : null
  const seen = snapshot(model.value)
  let sentId = ''
  notice.value = ''; phase.value = '正在核对报价…'
  try {
    await loadModels()
    signal.throwIfAborted()
    if (canvasBlocked.value) { notice.value = '画布草稿状态已变化，暂不能提交。'; return }
    if (availability.value || amount.value === null) {
      notice.value = availability.value ? '未提交。当前无法确认此模型的授权或报价。' : '未提交。当前所选尺寸或时长暂无有效报价，请刷新后重新确认。'
      return
    }
    if (isDigitalHumanMode.value) {
      if (snapshot(model.value) !== seen || !digitalHumanSection.value?.ready) {
        notice.value = '报价或数字人参数已变化。请核对新设置，再次确认生成。'
        return
      }
      phase.value = '正在准备底片与音频…'
      const prepared = await digitalHumanSection.value.prepare()
      signal.throwIfAborted()
      const activeQuoteId = videoQuoteId(model.value, false)
      if (!activeQuoteId) {
        notice.value = '当前所选数字人档位暂无有效报价，请刷新后重新确认。'
        return
      }
      const body: VideoSubmission = {
        request_id: crypto.randomUUID(),
        model: model.value.id,
        quote_id: activeQuoteId,
        prompt: prompt.value.trim(),
        seconds: prepared.seconds,
        size: prepared.size,
        crop_mode: prepared.cropMode,
        media: prepared.media,
      }
      const wireSize = new Blob([JSON.stringify(body).replace(/[<>&\u2028\u2029]/g, c => `\\u${c.charCodeAt(0).toString(16).padStart(4, '0')}`)]).size
      if (wireSize > 24 * 1024 * 1024) {
        notice.value = '编码后的数字人请求超过 24 MiB，建议先将较长的底片或音频存入数字资产库后引用。未提交。'
        return
      }
      if (!sameOwner()) return
      const pendingJob: VideoJob = {
        id: body.request_id,
        model: body.model,
        status: 'submitting',
        seconds: prepared.seconds,
        size: prepared.size,
        created_at: new Date().toISOString(),
        parameters: {
          ...(generatePromptShortTitle(body.prompt) ? { title: generatePromptShortTitle(body.prompt) } : {}),
          material_mode: 'references',
          reference_count: prepared.media.length,
          reference_kinds: [prepared.inputKind, 'audio'],
          duration_mode: videoDurationMode(model.value),
          crop_mode: prepared.cropMode,
          input_kind: prepared.inputKind,
        },
      }
      props.reserve(body.request_id, pendingJob); sentId = body.request_id; phase.value = '正在提交…'
      const job = await videoStudio.create(body, signal)
      signal.throwIfAborted()
      if (!job || job.id !== sentId) throw new Error('任务回执不匹配')
      digitalHumanSection.value?.reset(); draftCleared.value = true; emit('accepted', job)
      return
    }
    if (h3TextSizeDurationBlocked.value) { notice.value = h3CombinationNotice.value; return }
    const requiresCanvasMedia = Boolean(activeCanvas && (activeCanvas.hasSourceImage || activeCanvas.hasTailFrameSource))
    if (requiresCanvasMedia && (!supportsMaterials.value || !materials.value?.canvasSourceIntact)) {
      notice.value = '当前画布分支约定的固定来源素材已被移除、替换、调序或与当前模型不兼容，未绑定画布也未提交视频。请恢复约定素材、返回画布调整来源，或脱离画布另建独立任务。'
      return
    }
    if (snapshot(model.value) !== seen || (supportsMaterials.value && !materials.value?.ready)) { notice.value = '报价或可用设置已变化。请核对新设置，再次确认生成。'; return }
    phase.value = '正在检查素材…'
    const images = supportsMaterials.value ? await materials.value!.prepare(signal) : {}
    signal.throwIfAborted()
    const hasPreparedMedia = Boolean(images.first_frame || images.last_frame || images.references?.length)
    if (model.value.id === 'minimax/h3' && !isAutomatic(model.value) && seconds.value === 4 && size.value.trim().toLowerCase() === '1344x768' && !hasPreparedMedia) {
      notice.value = '当前组合不可用：标准 H3（minimax/h3）不支持「4 秒 + 1344 × 768 + 纯文本」请求，未提交。'
      return
    }
    if (requiresCanvasMedia) {
      const primaryMedia = images.first_frame || images.references?.[0]
      if (!primaryMedia) {
        notice.value = '未能携带画布分支约定的固定来源素材，已中止绑定与提交。'
        return
      }
    }
    const preparedHasRefVideo = Boolean(images.references?.some(value => videoReferenceKind(value) === 'video'))
    if (isCCVideoModel(model.value) && preparedHasRefVideo !== hasReferenceVideo.value) {
      notice.value = '参考视频状态已变化，请重新核对报价后再提交。'
      return
    }
    const activeQuoteId = videoQuoteId(model.value, preparedHasRefVideo)
    if (!activeQuoteId) {
      notice.value = '当前所选素材与尺寸暂无有效报价，请刷新后重新确认。'
      return
    }
    const muse = model.value.muse_options
    const body: VideoSubmission = {
      request_id: crypto.randomUUID(),
      model: model.value.id,
      quote_id: activeQuoteId,
      prompt: prompt.value.trim(),
      ...(isAutomatic(model.value) ? {} : { seconds: seconds.value }),
      ...(size.value ? { size: size.value } : {}),
      ...(hasSeed.value && rawSeed.value !== '' ? { seed: Number(rawSeed.value) } : {}),
      ...(hasAudioOption.value && audioChoice.value !== '' ? { audio: audioChoice.value === 'true' } : {}),
      ...(hasWatermarkOption.value && watermarkChoice.value !== '' ? { watermark: watermarkChoice.value === 'true' } : {}),
      ...(hasPromptExtendOption.value && promptExtendChoice.value !== '' ? { prompt_extend: promptExtendChoice.value === 'true' } : {}),
      ...images,
      ...(muse && nativeSize.value.trim() ? { native_size: nativeSize.value.trim() } : {}),
      ...(muse && resolution.value.trim() ? { resolution: resolution.value.trim() } : {}),
      ...(muse && rawTimeout.value !== '' ? { timeout: Number(rawTimeout.value) } : {}),
      ...(muse && extra.value.trim() ? { extra: extra.value.trim() } : {}),
      ...(muse && preparedHasRefVideo && museVideoMode.value ? { video_mode: museVideoMode.value } : {}),
    }
    const maxMiB = videoFrameRequestMiB(model.value) ?? 24
    const wireSize = new Blob([JSON.stringify(body).replace(/[<>&\u2028\u2029]/g, c => `\\u${c.charCodeAt(0).toString(16).padStart(4, '0')}`)]).size
    if (wireSize > maxMiB * 1024 * 1024) { notice.value = `编码后的请求超过 ${maxMiB} MiB，请缩小或减少素材。未提交。`; return }
    if (!sameOwner()) return
    if (activeCanvas) {
      const current = canvasReady.value
      if (
        !current ||
        draftCleared.value ||
        current.canvasId !== activeCanvas.canvasId ||
        current.nodeId !== activeCanvas.nodeId ||
        current.revision !== activeCanvas.revision
      ) {
        notice.value = '画布草稿已离开或变更，本次未提交视频任务。'
        return
      }
      phase.value = '正在绑定画布草稿…'
      try {
        await creativeCanvasApi.bindAttempt(
          activeCanvas.canvasId,
          activeCanvas.nodeId,
          body.request_id,
          activeCanvas.revision,
          signal,
        )
        signal.throwIfAborted()
      } catch (bindError) {
        if (signal.aborted) return
        const formatted = formatCanvasBindError(bindError)
        notice.value = formatted.message
        if (formatted.conflict) emit('canvasConflict', formatted.message)
        return
      }
    }
    if (!sameOwner()) return
    const referenceKinds = images.references?.map(value => videoReferenceKind(value)).filter((kind): kind is VideoReferenceKind => Boolean(kind))
    const pendingJob: VideoJob = {
      id: body.request_id,
      model: body.model,
      status: 'submitting',
      seconds: body.seconds ?? 0,
      size: body.size ?? '',
      created_at: new Date().toISOString(),
      parameters: {
        ...(generatePromptShortTitle(body.prompt) ? { title: generatePromptShortTitle(body.prompt) } : {}),
        material_mode: images.last_frame ? 'first_last_frame' : images.first_frame ? 'first_frame' : images.references?.length ? 'references' : 'text',
        reference_count: images.references?.length ?? 0,
        ...(referenceKinds?.length ? { reference_kinds: referenceKinds } : {}),
        duration_mode: videoDurationMode(model.value),
        ...(body.seed !== undefined ? { seed: body.seed } : {}),
        ...(body.audio !== undefined ? { audio: body.audio } : {}),
        ...(body.watermark !== undefined ? { watermark: body.watermark } : {}),
        ...(body.prompt_extend !== undefined ? { prompt_extend: body.prompt_extend } : {}),
        ...(body.native_size ? { native_size: body.native_size } : {}),
        ...(body.resolution ? { resolution: body.resolution } : {}),
        ...(body.timeout !== undefined ? { timeout: body.timeout } : {}),
        ...(body.extra ? { has_extra: true } : {}),
        ...(body.video_mode ? { video_mode: body.video_mode } : {}),
      },
    }
    props.reserve(body.request_id, pendingJob); sentId = body.request_id; phase.value = '正在提交…'
    const job = await videoStudio.create(body, signal)
    signal.throwIfAborted()
    if (!job || job.id !== sentId) throw new Error('任务回执不匹配')
    materials.value?.reset(); draftCleared.value = true; emit('accepted', job)
  } catch (error) {
    if (signal.aborted) return
    const { status, message, code } = errorInfo(error)
    if (!sentId) { notice.value = message || '准备失败，未提交视频。'; return }
    if (![400, 401, 402, 403, 404, 405, 409, 413, 415, 422, 429].includes(status)) {
      emit('unconfirmed', sentId)
      return
    }
    const conflict = status === 409
    if (conflict && /同一任务标识|idempoten|fingerprint|request_id_conflict/i.test(`${message} ${code}`)) {
      emit('unconfirmed', sentId)
      return
    }
    emit('rejected', sentId)
    if (conflict && /报价|价格|通道已变化|quote|price/i.test(`${message} ${code}`)) {
      await loadModels(); notice.value = '报价或模型配置已变化，本次请求未获接受。请核对新报价后重新确认。'
    } else if (status === 401) {
      clearCatalogState(401)
      catalogError.value = true
      notice.value = '登录已失效，本次请求被拒绝。请重新登录；不会自动重发。'
    } else if (status === 429 || conflict) notice.value = '本次请求被拒绝，请先查看已有任务或稍后再操作。不会自动切换模型。'
    else if (status === 402) notice.value = '余额或额度不足，本次请求被拒绝。'
    else if (status === 403) { clearCachedVideoModels(props.userId); await loadModels(); notice.value = '权限、可用状态或内容校验未通过，本次请求被拒绝。' }
    else notice.value = message || '请求被拒绝，请检查素材与设置后再确认。'
  } finally { phase.value = '' }
}
function restoreFocus() { if (opener?.isConnected) opener.focus(); opener = undefined }
function close() { if (sheet.value?.open) sheet.value.close() }
function onSheetEscape(event: KeyboardEvent) {
  if (event.defaultPrevented || picker.value?.isOpen || picker.value?.infoId) return
  event.preventDefault()
  close()
}
function open(trigger?: HTMLElement) {
  if (props.mobile && sheet.value && !sheet.value.open) { opener = trigger; sheet.value.showModal() }
  void nextTick(() => (props.heldId || promptInput.value?.disabled ? heading.value : promptInput.value)?.focus())
}
function useExample(trigger: HTMLElement) {
  if (!props.heldId && !busy.value && !prompt.value.includes(props.example)) prompt.value = [prompt.value.trimEnd(), props.example].filter(Boolean).join('\n')
  open(trigger)
}
const promptExpanded = ref(false)
const plainTextareaFocused = ref(false)
const inlineEditorFocused = ref(false)
const inlinePromptEditor = ref<InstanceType<typeof InlineStoryboardEditor> | null>(null)
const useInlineTimecodeEditor = computed(
  () => inlineEditorFocused.value || (!plainTextareaFocused.value && hasInlineTimecodes(prompt.value)),
)

function focusPromptField() {
  if (useInlineTimecodeEditor.value) {
    inlinePromptEditor.value?.focus()
  } else {
    promptInput.value?.focus()
  }
}

function togglePromptExpanded() {
  promptExpanded.value = !promptExpanded.value
  if (promptInput.value) {
    promptInput.value.style.height = ''
  }
}

function applyLibraryPrompt(text: string, force = false): boolean {
  const clean = formatStoryboardPrompt(text)
  if (!clean || props.heldId || busy.value || canvasActive.value) return false
  if (!force && prompt.value.trim()) return false
  plainTextareaFocused.value = false
  prompt.value = clean
  void nextTick(() => focusPromptField())
  return true
}
function clearDraft() {
  draftCleared.value = true
  materials.value?.reset()
  if (canvasActive.value) {
    prompt.value = ''
    notice.value = ''
    emit('clearCanvasDraft')
  }
  void nextTick(() => promptInput.value?.focus())
}
function freshDraft() {
  if (props.unconfirmed || props.submitting || busy.value) return
  emit('newDraft')
  if (canvasActive.value) emit('clearCanvasDraft')
  materials.value?.reset(); digitalHumanSection.value?.reset(); prompt.value = ''; seed.value = ''; audioChoice.value = ''; watermarkChoice.value = ''; promptExtendChoice.value = ''; nativeSize.value = ''; resolution.value = ''; timeout.value = ''; extra.value = ''; notice.value = ''
  void nextTick(() => promptInput.value?.focus())
}
function reuse(job: VideoJob, trigger?: HTMLElement) {
  if (props.unconfirmed || props.submitting || busy.value) return
  const target = models.value.find(item => item.id === job.model) ||
    digitalHumanModels.value.find(item => canonicalDigitalHumanId(item.id) === canonicalDigitalHumanId(job.model))
  if (!target) { notice.value = '原模型当前不可用，未回填参数。'; return }
  if (props.heldId) emit('newDraft')
  if (canvasActive.value) emit('clearCanvasDraft')
  materials.value?.reset(); digitalHumanSection.value?.reset(); draftCleared.value = true
  if (isDigitalHumanVideoModel(target)) {
    composerMode.value = 'digital_human'
    chooseDigitalHumanModel(target)
    if (job.size && target.sizes.includes(job.size)) {
      size.value = job.size
      dhCropMode.value = resolveDigitalHumanCropMode(target, job.size)
    } else if (job.parameters?.crop_mode === 'none' || job.parameters?.crop_mode === 'avatar_square') {
      dhCropMode.value = job.parameters.crop_mode
    }
    if (!isAutomatic(target) && secondsOptions(target).includes(job.seconds)) seconds.value = job.seconds
    prompt.value = ''
    notice.value = '已切换至数字人口播并回填原档位与画幅，请重新选取视频底片/人像图与驱动音频。'
    open(trigger)
    return
  }
  composerMode.value = 'standard'
  choose(target)
  if (!isAutomatic(target) && secondsOptions(target).includes(job.seconds)) seconds.value = job.seconds
  nativeSize.value = target.muse_options && job.parameters?.native_size ? job.parameters.native_size : ''
  if (nativeSize.value) size.value = ''
  else if (job.size && target.sizes.includes(job.size)) size.value = job.size
  else if (!job.size) size.value = ''
  seed.value = target.supports_seed && job.parameters?.seed !== undefined ? String(job.parameters.seed) : ''
  audioChoice.value = target.supports_audio === true && typeof job.parameters?.audio === 'boolean' ? String(job.parameters.audio) as OptionalBoolChoice : ''
  watermarkChoice.value = target.supports_watermark === true && typeof job.parameters?.watermark === 'boolean' ? String(job.parameters.watermark) as OptionalBoolChoice : ''
  promptExtendChoice.value = target.supports_prompt_extend === true && typeof job.parameters?.prompt_extend === 'boolean' ? String(job.parameters.prompt_extend) as OptionalBoolChoice : ''
  resolution.value = target.muse_options && job.parameters?.resolution ? job.parameters.resolution : ''
  timeout.value = target.muse_options && job.parameters?.timeout !== undefined ? String(job.parameters.timeout) : ''
  extra.value = ''; prompt.value = ''; notice.value = '已回填仍兼容的已记录参数。历史未保存文字描述、补充文本和本地素材，请重新提供并确认当前报价。'
  open(trigger)
}
watch(() => props.canvasDraft, (next, prev) => {
  if (next.status === 'ready') {
    const changed =
      prev?.status !== 'ready' ||
      prev.canvasId !== next.canvasId ||
      prev.nodeId !== next.nodeId ||
      prev.revision !== next.revision
    if (changed) {
      draftCleared.value = false
      if (!props.heldId) prompt.value = next.prompt
      notice.value = ''
    }
  }
})
watch(() => props.heldId, (nextHeld, prevHeld) => {
  if (!nextHeld && prevHeld && props.canvasDraft.status === 'ready' && !draftCleared.value) {
    prompt.value = props.canvasDraft.prompt
    notice.value = ''
  }
})
function onWindowRevalidate() {
  if (
    typeof document === 'undefined' ||
    document.visibilityState !== 'visible' ||
    !sameOwner() ||
    busy.value ||
    props.heldId ||
    loading.value ||
    catalogAuthError.value === 401 ||
    catalogAuthError.value === 403
  ) {
    return
  }
  if (Date.now() - lastCatalogCheckAt >= 60_000) {
    void loadModels()
  }
}

const stopOwnerWatch = observeVideoOwner(props.userId, () => {
  modelsController?.abort()
  clearCatalogState(401)
})

watch(() => props.mobile, v => { if (!v) close() })
onMounted(() => {
  window.addEventListener('focus', onWindowRevalidate)
  document.addEventListener('visibilitychange', onWindowRevalidate)
  void loadModels()
})
onBeforeUnmount(() => {
  window.removeEventListener('focus', onWindowRevalidate)
  document.removeEventListener('visibilitychange', onWindowRevalidate)
  stopOwnerWatch()
  modelsController?.abort()
  lifetime.abort()
  picker.value?.close()
  close()
})
async function resolveComposerPrimaryImage(): Promise<File | null> {
  return (await materials.value?.primaryImageFile()) ?? null
}

async function continueFromFrame(job: VideoJob, file: File, label = '尾帧', trigger?: HTMLElement) {
  if (props.unconfirmed || props.submitting || busy.value) return
  if (props.heldId) emit('newDraft')
  if (canvasActive.value) emit('clearCanvasDraft')
  materials.value?.reset()
  digitalHumanSection.value?.reset()
  draftCleared.value = true
  composerMode.value = 'standard'
  const direct = standardModels.value.find(item => item.id === job.model && (item.supports_frames || videoReferenceLimit(item, 'image') > 0))
  const fallback = standardModels.value.find(item => item.supports_frames) ?? standardModels.value.find(item => videoReferenceLimit(item, 'image') > 0) ?? standardModels.value[0]
  const target = direct ?? fallback
  if (!target) {
    notice.value = '当前没有支持图生视频的模型可用于续写，请稍后再试。'
    open(trigger)
    return
  }
  choose(target)
  if (!isAutomatic(target) && secondsOptions(target).includes(job.seconds)) seconds.value = job.seconds
  if (job.size && target.sizes.includes(job.size)) size.value = job.size
  await nextTick()
  const attached = await materials.value?.setFirstFrameFile(file)
  prompt.value = ''
  notice.value = attached
    ? `已提取上一条成片的${label}并自动载入首帧，直接描述下一段镜头剧情即可无缝续拍。`
    : `已切换至 ${videoModelDisplayName(target.id)}，但未能自动载入${label}，请手动检查首帧素材。`
  open(trigger)
  void nextTick(() => promptInput.value?.focus())
}

const activeCharacter = ref<CharacterCardBundle | null>(null)
const applyingCharacter = ref(false)
const pendingDhCharacterId = ref('')

const showCharacterFirstFrameOptIn = computed(() => {
  if (!activeCharacter.value || !model.value || composerMode.value === 'digital_human') return false
  const hasImageRef = pickCharacterImageMediaRefs(activeCharacter.value, 1).length > 0
  return hasImageRef && model.value.supports_frames && videoReferenceLimit(model.value, 'image') === 0
})

function clearActiveCharacter() {
  activeCharacter.value = null
}

watch(
  () => [isDigitalHumanMode.value, digitalHumanSection.value, pendingDhCharacterId.value] as const,
  ([dhMode, section, charId]) => {
    if (dhMode && section && charId) {
      pendingDhCharacterId.value = ''
      void section.applyCharacter(charId)
    }
  },
  { flush: 'post' },
)

async function applyActiveCharacterAsFirstFrame() {
  if (!activeCharacter.value) return
  const refs = pickCharacterImageMediaRefs(activeCharacter.value, 1)
  if (!refs.length) return
  applyingCharacter.value = true
  try {
    const res = await materials.value?.setCharacterAssetReferences(
      refs.map(ref => ({
        uri: ref.asset_uri,
        label: `${activeCharacter.value?.asset.name || '角色'} · ${ref.slot}`,
        mimeType: ref.mime_type || 'image/png',
        contentPath: ref.content_path,
        slot: ref.slot,
      })),
      { preferFirstFrame: true },
    )
    if (res?.attached) {
      notice.value = `已将 ${activeCharacter.value.mention_token || `@${activeCharacter.value.handle}`} 主定妆照零上传载入首帧。`
    }
  } finally {
    applyingCharacter.value = false
  }
}

async function onSelectCharacter(bundle: CharacterCardBundle) {
  activeCharacter.value = bundle
  prompt.value = mergeCharacterPrompt(prompt.value, bundle)
  const refs = pickCharacterImageMediaRefs(bundle, 3)
  const token = bundle.mention_token || `@${bundle.handle}`
  if (!refs.length) {
    notice.value = `已注入角色 ${token} 的外观锚点词。`
    return
  }
  applyingCharacter.value = true
  try {
    await nextTick()
    const res = await materials.value?.setCharacterAssetReferences(
      refs.map(ref => ({
        uri: ref.asset_uri,
        label: `${bundle.asset.name} · ${ref.slot}`,
        mimeType: ref.mime_type || 'image/png',
        contentPath: ref.content_path,
        slot: ref.slot,
      })),
      { preferFirstFrame: false },
    )
    if (res && res.attached > 0) {
      const dropHint = res.dropped > 0 ? `（按当前模型上限自动精简 ${res.dropped} 张）` : ''
      notice.value = `已召唤角色 ${token}，自动注入外观锚点并零上传挂载 ${res.attached} 张多角度参考图${dropHint}。`
    } else if (model.value?.supports_frames) {
      notice.value = `已注入角色 ${token} 的外观锚点词。当前模型仅支持首尾帧，未默认将定妆照锁为首帧，可按需点击「将定妆照设为首帧」。`
    } else {
      notice.value = `已注入角色 ${token} 的外观锚点词（当前模型不支持参考图输入）。`
    }
  } catch {
    notice.value = `已注入角色 ${token} 的外观锚点词。`
  } finally {
    applyingCharacter.value = false
  }
}

async function applyCharacterHandoff(handoff: CharacterWorkbenchHandoff) {
  if (!handoff) return
  if (handoff.target === 'digital_human') {
    composerMode.value = 'digital_human'
    pendingDhCharacterId.value = handoff.character_id
    await nextTick()
    if (isDigitalHumanMode.value && digitalHumanSection.value) {
      pendingDhCharacterId.value = ''
      await digitalHumanSection.value.applyCharacter(handoff.character_id)
    }
    notice.value = `已带入角色 ${handoff.mention_token} 至数字人工作台，正在自动匹配可用底片与绑定声纹。`
    return
  }
  composerMode.value = 'standard'
  if (handoff.prompt.trim()) {
    prompt.value = prompt.value.trim() ? `${handoff.prompt.trim()}\n${prompt.value.trim()}` : handoff.prompt.trim()
  }
  const refs = (handoff.reference_images || []).slice(0, 3)
  if (!refs.length) {
    notice.value = `已载入角色 ${handoff.mention_token} 的外观描述。`
    return
  }
  applyingCharacter.value = true
  try {
    await nextTick()
    const res = await materials.value?.setCharacterAssetReferences(
      refs.map(ref => ({
        uri: ref.asset_uri,
        label: `${handoff.name} · ${ref.slot}`,
        mimeType: ref.mime_type || 'image/png',
        contentPath: ref.content_path,
        slot: ref.slot,
      })),
      { preferFirstFrame: false },
    )
    notice.value = res && res.attached > 0
      ? `已带入角色 ${handoff.mention_token}（外观描述 + ${res.attached} 张零上传参考图）。`
      : `已载入角色 ${handoff.mention_token} 的外观描述。`
  } catch {
    notice.value = `已载入角色 ${handoff.mention_token} 的外观描述。`
  } finally {
    applyingCharacter.value = false
  }
}

watch(isDigitalHumanMode, next => {
  emit('modeChange', next ? 'digital_human' : 'standard')
}, { immediate: true })

defineExpose({ open, close, useExample, applyLibraryPrompt, applyCharacterHandoff, reuse, continueFromFrame, setComposerMode: switchComposerMode })
</script>

<style scoped>
.vs-mode-block {
  display: grid;
  gap: 6px;
}
.vs-mode-tabs {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
.vs-mode-tab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-height: 40px;
  padding: 7px 10px;
  border: 1px solid var(--vs-line-strong);
  border-radius: 11px;
  background: color-mix(in srgb, var(--vs-field) 92%, var(--vs-surface));
  color: var(--vs-ink);
  font-size: 0.8125rem;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease, color 0.16s ease, box-shadow 0.16s ease;
}
.vs-mode-tab-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  flex: 0 0 auto;
  color: var(--vs-muted);
  transition: color 0.16s ease;
}
.vs-mode-tab-icon svg {
  width: 16px;
  height: 16px;
}
.vs-mode-tab-label {
  line-height: 1.2;
}
.vs-mode-tab:hover:not(:disabled):not([aria-selected='true']) {
  border-color: color-mix(in srgb, var(--vs-accent) 48%, var(--vs-line-strong));
  background: var(--vs-hover);
}
.vs-mode-tab:hover:not(:disabled):not([aria-selected='true']) .vs-mode-tab-icon {
  color: var(--vs-ink);
}
.vs-char-optin {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 10px;
  border-radius: 9px;
  border: 1px dashed var(--vs-line-strong);
  background: color-mix(in srgb, var(--vs-field) 84%, var(--vs-surface));
  font-size: 0.72rem;
  color: var(--vs-muted);
}
.vs-mode-tab[aria-selected='true'] {
  border-color: var(--vs-accent);
  background: color-mix(in srgb, var(--vs-soft) 92%, var(--vs-surface));
  color: var(--vs-accent);
  font-weight: 700;
  box-shadow: 0 2px 10px -4px rgba(15, 23, 42, 0.25), inset 0 1px 0 rgba(255, 255, 255, 0.12);
}
.vs-mode-tab[aria-selected='true'] .vs-mode-tab-icon {
  color: var(--vs-accent);
}
.vs-mode-tab:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.vs-mode-tab-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 999px;
  border: 1px solid var(--vs-soft-line);
  background: var(--vs-soft);
  color: var(--vs-accent);
  font-size: 0.65rem;
  font-weight: 700;
  line-height: 1.35;
}
.vs-mode-tab[aria-selected='true'] .vs-mode-tab-badge {
  border-color: transparent;
  background: var(--vs-accent);
  color: var(--vs-on-accent);
}
.vs-price {
  flex-wrap: wrap;
}
.vs-price-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

/* Modern AI Tool Duration Stepper + Aurora Glass Slider */
.vs-duration-stepper {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--vs-line);
  border-radius: 999px;
  background: color-mix(in srgb, var(--vs-field) 86%, transparent);
  -webkit-backdrop-filter: blur(12px);
  backdrop-filter: blur(12px);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.35);
}
.vs-stepper-btn {
  display: inline-grid;
  place-items: center;
  width: 22px;
  height: 22px;
  min-height: 22px;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: transparent;
  color: var(--vs-muted);
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1;
  cursor: pointer;
  transition: background-color 0.14s ease, color 0.14s ease, transform 0.12s ease;
}
.vs-stepper-btn:hover:not(:disabled) {
  background: var(--vs-soft);
  color: var(--vs-accent);
}
.vs-stepper-btn:active:not(:disabled) {
  transform: scale(0.92);
}
.vs-stepper-btn:disabled {
  opacity: 0.32;
  cursor: not-allowed;
}
.vs-stepper-val {
  min-width: 34px;
  padding: 0 4px;
  text-align: center;
  color: var(--vs-accent);
  font-size: 0.78rem;
  font-weight: 750;
  font-variant-numeric: tabular-nums;
  letter-spacing: -0.01em;
}

.vs-slider-box {
  display: grid;
  gap: 8px;
  padding: 14px 14px 10px;
  border: 1px solid var(--vs-line);
  border-radius: 14px;
  background:
    linear-gradient(180deg, color-mix(in srgb, var(--vs-surface) 74%, transparent), color-mix(in srgb, var(--vs-field) 88%, transparent));
  -webkit-backdrop-filter: blur(16px) saturate(150%);
  backdrop-filter: blur(16px) saturate(150%);
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.4),
    0 2px 10px -6px rgba(15, 23, 42, 0.14);
  transition: border-color 0.18s ease, box-shadow 0.2s ease;
}
.vs-slider-box:hover,
.vs-slider-box.is-dragging {
  border-color: color-mix(in srgb, var(--vs-accent) 42%, var(--vs-line));
  box-shadow:
    inset 0 1px 0 rgba(255, 255, 255, 0.45),
    0 0 0 3px color-mix(in srgb, var(--vs-accent) 10%, transparent);
}
.vs-slider-shell {
  position: relative;
  display: flex;
  align-items: center;
  height: 22px;
}
.vs-slider-bubble {
  position: absolute;
  bottom: calc(100% + 4px);
  left: clamp(14px, var(--vs-progress, 0%), calc(100% - 14px));
  transform: translateX(-50%) translateY(4px) scale(0.92);
  padding: 2px 7px;
  border: 1px solid color-mix(in srgb, var(--vs-accent) 36%, transparent);
  border-radius: 999px;
  background: var(--vs-surface);
  color: var(--vs-accent);
  font-size: 0.6875rem;
  font-weight: 750;
  font-variant-numeric: tabular-nums;
  box-shadow: 0 6px 16px -6px rgba(15, 23, 42, 0.28);
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.14s ease, transform 0.14s ease;
  z-index: 3;
}
.vs-slider-box:hover .vs-slider-bubble,
.vs-slider-box.is-dragging .vs-slider-bubble {
  opacity: 1;
  transform: translateX(-50%) translateY(0) scale(1);
}
.vs-slider-track {
  position: absolute;
  left: 0;
  right: 0;
  height: 5px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--vs-line-strong, var(--vs-line)) 65%, transparent);
  overflow: hidden;
  pointer-events: none;
}
.vs-slider-fill {
  height: 100%;
  width: 100%;
  border-radius: 999px;
  background: linear-gradient(90deg, #38bdf8 0%, #6366f1 52%, var(--vs-accent) 100%);
  box-shadow: 0 0 12px color-mix(in srgb, var(--vs-accent) 55%, transparent);
  transform-origin: left center;
  transform: scaleX(calc(var(--vs-progress-ratio, 0)));
  transition: transform 0.08s ease-out;
}
.vs-prompt-toolbar {
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: 6px;
}
.vs-slider-dots {
  position: absolute;
  inset: 0 8px;
  pointer-events: none;
  z-index: 1;
}
.vs-slider-dot {
  position: absolute;
  top: 50%;
  width: 5px;
  height: 5px;
  border-radius: 50%;
  transform: translate(-50%, -50%);
  background: var(--vs-surface);
  border: 1.5px solid color-mix(in srgb, var(--vs-muted) 45%, transparent);
  transition: border-color 0.15s ease, background-color 0.15s ease;
}
.vs-slider-dot.is-passed {
  border-color: var(--vs-accent);
  background: #ffffff;
}
.vs-range-glass {
  position: relative;
  z-index: 2;
  width: 100%;
  height: 22px;
  margin: 0;
  padding: 0;
  border: 0;
  appearance: none;
  -webkit-appearance: none;
  background: transparent;
  cursor: pointer;
}
.vs-range-glass:focus-visible {
  outline: none;
}
.vs-range-glass::-webkit-slider-thumb {
  appearance: none;
  -webkit-appearance: none;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  border: 2.5px solid var(--vs-accent);
  background: radial-gradient(circle at 35% 30%, #ffffff 45%, #e2e8f0 100%);
  box-shadow:
    0 2px 8px rgba(15, 23, 42, 0.24),
    0 0 0 3px color-mix(in srgb, var(--vs-accent) 16%, transparent);
  transition: transform 0.16s cubic-bezier(0.22, 1, 0.36, 1), box-shadow 0.16s ease;
}
.vs-range-glass::-webkit-slider-thumb:hover,
.vs-slider-box.is-dragging .vs-range-glass::-webkit-slider-thumb {
  transform: scale(1.15);
  box-shadow:
    0 3px 12px rgba(15, 23, 42, 0.3),
    0 0 0 5px color-mix(in srgb, var(--vs-accent) 24%, transparent);
}
.vs-range-glass::-moz-range-thumb {
  width: 18px;
  height: 18px;
  border-radius: 50%;
  border: 2.5px solid var(--vs-accent);
  background: #ffffff;
  box-shadow: 0 2px 8px rgba(15, 23, 42, 0.24);
}
.vs-pricing-tier-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  padding: 6px 9px;
  border: 1px solid var(--vs-line);
  border-radius: 10px;
  background: var(--vs-field);
  font-size: 0.72rem;
  line-height: 1.35;
  font-variant-numeric: tabular-nums;
}
.vs-pricing-tier-bar.is-ramp {
  border-color: rgba(16, 185, 129, 0.24);
  background: rgba(16, 185, 129, 0.06);
}
.vs-pricing-tier-bar.is-ramp.is-active-discount {
  border-color: rgba(16, 185, 129, 0.42);
  background: rgba(16, 185, 129, 0.11);
}
.vs-tier-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--vs-soft);
  color: var(--vs-accent);
  font-size: 0.65rem;
  font-weight: 700;
  white-space: nowrap;
}
.vs-pricing-tier-bar.is-ramp .vs-tier-badge {
  background: rgba(16, 185, 129, 0.15);
  color: #047857;
}
.dark .vs-pricing-tier-bar.is-ramp .vs-tier-badge {
  background: rgba(16, 185, 129, 0.22);
  color: #6ee7b7;
}
.vs-tier-formula {
  color: var(--vs-ink);
  font-weight: 600;
}
.vs-tier-effective {
  margin-left: auto;
  color: var(--vs-muted);
  font-size: 0.68rem;
  font-weight: 600;
  white-space: nowrap;
}
.vs-slider-dot.is-switch {
  background: #10b981;
  box-shadow: 0 0 0 2px rgba(16, 185, 129, 0.22);
}
.vs-slider-scale {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 4px;
}
.vs-scale-mark {
  display: inline-flex;
  flex-direction: column;
  align-items: center;
  gap: 1px;
  min-height: 20px;
  padding: 2px 5px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--vs-muted);
  font-size: 0.6875rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  line-height: 1.2;
  cursor: pointer;
  transition: color 0.14s ease, background-color 0.14s ease;
}
.vs-scale-mark:hover {
  color: var(--vs-ink);
  background: var(--vs-soft);
}
.vs-scale-mark.is-active {
  color: var(--vs-accent);
  font-weight: 750;
  background: var(--vs-soft);
}
.vs-scale-sec {
  display: inline-flex;
  align-items: center;
  gap: 2px;
}
.vs-scale-tag {
  font-style: normal;
  padding: 0 3px;
  border-radius: 4px;
  background: rgba(16, 185, 129, 0.16);
  color: #047857;
  font-size: 0.58rem;
  font-weight: 750;
  line-height: 1.3;
}
.dark .vs-scale-tag {
  background: rgba(16, 185, 129, 0.24);
  color: #6ee7b7;
}
.vs-scale-price {
  font-size: 0.625rem;
  font-weight: 550;
  color: var(--vs-muted);
  opacity: 0.9;
}
.vs-scale-mark.is-active .vs-scale-price {
  color: var(--vs-accent);
  opacity: 1;
}
.vs-scale-mark.is-switch .vs-scale-price {
  color: #047857;
}
.dark .vs-scale-mark.is-switch .vs-scale-price {
  color: #6ee7b7;
}

/* 2-Column Resolution + Aspect Ratio LiquidSelect Row */
.vs-size-row {
  display: grid;
  grid-template-columns: minmax(0, 0.92fr) minmax(0, 1.08fr);
  gap: 10px;
  align-items: start;
}
.vs-size-row.is-single {
  grid-template-columns: minmax(0, 1fr);
}

/* Liquid Glass Tri-state Boolean Toggles (Wan 3.0 audio / watermark / prompt_extend) */
.vs-bool-grid {
  display: grid;
  gap: 9px;
}
.vs-bool-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.vs-bool-label {
  display: grid;
  gap: 1px;
  min-width: 0;
}
.vs-bool-label > span {
  font-size: 0.78rem;
  font-weight: 650;
  color: var(--vs-ink);
}
.vs-bool-label > small {
  font-size: 0.68rem;
  color: var(--vs-muted);
}
.vs-tristate {
  display: inline-grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--vs-line);
  border-radius: 10px;
  background: color-mix(in srgb, var(--vs-surface) 76%, transparent);
  flex-shrink: 0;
}
.vs-tristate-btn {
  min-width: 40px;
  height: 26px;
  min-height: 26px;
  padding: 0 7px;
  border: 1px solid transparent;
  border-radius: 7px;
  background: transparent;
  color: var(--vs-muted);
  font-size: 0.72rem;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.14s ease;
}
.vs-tristate-btn:hover {
  color: var(--vs-ink);
}
.vs-tristate-btn[aria-pressed="true"] {
  border-color: color-mix(in srgb, var(--vs-accent) 34%, transparent);
  background: var(--vs-soft);
  color: var(--vs-accent);
  font-weight: 700;
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.35);
}
</style>
