package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// AudioSpeech handles unified OpenAI-compatible TTS requests (POST /v1/audio/speech,
// /audio/speech, /v1/tts, /tts) for OpenAI-gateway-family platforms and composite
// TTS groups targeting OpenAI-compatible or Alibaba Cloud DashScope/Qwen TTS accounts.
func (h *OpenAIGatewayHandler) AudioSpeech(c *gin.Context) {
	c.Request = c.Request.WithContext(service.WithPermanentMediaFunding(c.Request.Context()))
	streamStarted := false
	requestStart := time.Now()

	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil {
		h.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	reqLog := requestLogger(
		c,
		"handler.openai_gateway.audio_speech",
		zap.Int64("user_id", subject.UserID),
		zap.Int64("api_key_id", apiKey.ID),
		zap.Any("group_id", apiKey.GroupID),
	)
	if !h.ensureResponsesDependencies(c, reqLog) {
		return
	}

	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if handleRequestBodyReadError(c, reqLog, err) {
			return
		}
		status, message := requestBodyReadFailure(reqLog, c.Request, err)
		h.errorResponse(c, status, "invalid_request_error", message)
		return
	}
	if len(body) == 0 || !gjson.ValidBytes(body) {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Request body must be a valid JSON object")
		return
	}

	reqModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	if reqModel == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}
	inputText := service.ExtractTTSInputText(body)
	if inputText == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "input is required")
		return
	}

	ensureCompositeTargetPlatform(c, apiKey, reqModel)
	effectivePlatform := effectiveAPIKeyPlatform(c, apiKey)
	if candidates, isPool := compositeAccountPoolCandidates(c); isPool {
		for _, cand := range candidates {
			if !domain.UsesOpenAIGateway(cand) {
				h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Model is not supported by this OpenAI-compatible audio speech endpoint")
				return
			}
		}
		effectivePlatform = ""
	} else if !domain.UsesOpenAIGateway(effectivePlatform) {
		h.errorResponse(c, http.StatusNotFound, "not_found_error", "Audio Speech API is not supported for this platform")
		return
	}

	reqLog = reqLog.With(zap.String("model", reqModel))
	setOpsRequestContext(c, reqModel, false)
	setOpsEndpointContext(c, "", int16(service.RequestTypeSync))

	auditBody := body
	if b, marshalErr := json.Marshal(map[string]any{
		"messages": []map[string]any{{"role": "user", "content": inputText}},
	}); marshalErr == nil {
		auditBody = b
	}
	if decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIChat, reqModel, auditBody); decision != nil && !decision.AllowNextStage {
		h.openAISecurityAuditError(c, decision)
		return
	}

	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, reqModel)
	forwardModel := openAIChannelForwardModel(channelMapping, reqModel)

	// Multi-user custom voice isolation & pinned upstream account binding:
	// block cross-tenant voice theft and route enrolled custom voices back to
	// the exact upstream account where the voice was enrolled.
	var pinnedVoiceAccountID int64
	if h.customVoiceService != nil {
		if reqVoice := service.ExtractTTSVoiceID(body); reqVoice != "" {
			resolvedVoice, voiceErr := h.customVoiceService.ResolveVoiceForUserTTS(c.Request.Context(), subject.UserID, reqVoice)
			if voiceErr == nil && resolvedVoice.Matched {
				voiceErr = h.gatewayService.CheckWalletVoiceBinding(c.Request.Context(), h.apiKeyService, resolvedVoice.Voice)
			}
			if errors.Is(voiceErr, service.ErrVoiceAccountUnavailable) {
				h.errorResponse(c, 503, "CUSTOM_VOICE_ACCOUNT_UNAVAILABLE", "Bound voice account unavailable")
				return
			}
			if voiceErr != nil {
				reqLog.Error("openai_audio_speech.custom_voice_lookup_failed", zap.Error(voiceErr))
				h.errorResponse(c, http.StatusInternalServerError, "server_error", "Failed to validate custom voice")
				return
			}
			if resolvedVoice.ForeignOwned {
				h.errorResponse(c, http.StatusNotFound, "not_found_error", "Custom voice not found")
				return
			}
			if resolvedVoice.Matched && resolvedVoice.Voice != nil {
				body = service.ReplaceVoiceInTTSBody(body, resolvedVoice.Voice.UpstreamVoiceID)
				pinnedVoiceAccountID = resolvedVoice.Voice.AccountID
			}
		}
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	service.SetOpsLatencyMs(c, service.OpsAuthLatencyMsKey, time.Since(requestStart).Milliseconds())

	userReleaseFunc, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, false, &streamStarted, reqLog)
	if !acquired {
		return
	}
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		reqLog.Info("openai_audio_speech.billing_check_failed", zap.Error(err))
		status, code, message, retryAfter := billingErrorDetails(err, c)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.errorResponse(c, status, code, message)
		return
	}

	estChars := service.CountGenericTTSBillableChars(inputText)
	if service.IsDashScopeQwenTTSModel(forwardModel) {
		estChars = service.CountQwenTTSBillableChars(inputText)
	}
	inflightReq := service.InflightEstimateRequest{
		Model:      reqModel,
		BodyBytes:  len(body),
		Kind:       service.InflightEstimateAudio,
		AudioMode:  "tts",
		AudioUnits: float64(estChars) / 1e6,
	}
	inflightDone, inflightErr := reserveInflightBalance(c, h.billingCacheService, h.gatewayService, apiKey, subscription, inflightReq)
	if inflightErr != nil {
		status, code, message, retryAfter := billingErrorDetails(inflightErr)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.errorResponse(c, status, code, message)
		return
	}
	defer inflightDone()

	profitVetoCount := 0
	failedAccountIDs := make(map[int64]struct{})
	var lastFailoverErr *service.UpstreamFailoverError
	switchCount := 0
	maxAccountSwitches := h.maxAccountSwitches
	if maxAccountSwitches <= 0 {
		maxAccountSwitches = 3
	}
	routingStart := time.Now()

	audioPricingCtx, pricingAt := h.gatewayService.WithOpenAIRequestPricingContext(c.Request.Context(), apiKey.GroupID)
	c.Request = c.Request.WithContext(audioPricingCtx)

	var targetPlatformArgs []string
	if effectivePlatform != "" {
		targetPlatformArgs = []string{effectivePlatform}
	}
	noAccountPlatform := effectivePlatform
	if noAccountPlatform == "" {
		noAccountPlatform = service.PlatformOpenAI
	}

	for {
		var (
			selection *service.AccountSelectionResult
			err       error
		)
		if wallet := cliSpeech(c); wallet != nil {
			selection, err = wallet.pick(c, failedAccountIDs, pinnedVoiceAccountID, forwardModel)
		} else if pinnedVoiceAccountID > 0 {
			if _, alreadyFailed := failedAccountIDs[pinnedVoiceAccountID]; alreadyFailed {
				if lastFailoverErr != nil {
					h.handleFailoverExhausted(c, lastFailoverErr, false)
				} else {
					h.errorResponse(c, http.StatusServiceUnavailable, "service_unavailable", "Bound account for this custom voice is temporarily unavailable")
				}
				return
			}
			selection, err = h.gatewayService.SelectPinnedAccountForCustomVoice(c.Request.Context(), apiKey.GroupID, pinnedVoiceAccountID, forwardModel)
		} else {
			selection, _, err = h.gatewayService.SelectAccountWithSchedulerForCapability(
				c.Request.Context(),
				apiKey.GroupID,
				"",
				"",
				forwardModel,
				failedAccountIDs,
				service.OpenAIUpstreamTransportHTTPSSE,
				service.OpenAIEndpointCapabilityChatCompletions,
				false,
				false,
				false,
				targetPlatformArgs...,
			)
		}
		if pinnedVoiceAccountID > 0 && (selection == nil || selection.Account == nil) {
			h.errorResponse(c, 503, "CUSTOM_VOICE_ACCOUNT_UNAVAILABLE", "Bound voice account unavailable")
			return
		}
		if err != nil {
			if failoverClientGone(c) {
				reqLog.Info("openai_audio_speech.account_select_aborted_client_disconnected", zap.Error(err))
				return
			}
			reqLog.Warn("openai_audio_speech.account_select_failed",
				zap.Error(err),
				zap.Int("excluded_account_count", len(failedAccountIDs)),
			)
			if len(failedAccountIDs) == 0 {
				cls := classifyNoAccountErrorFromGin(c, h.gatewayService, apiKey, reqModel, reqModel, noAccountPlatform)
				if !cls.ModelNotFound {
					markOpsRoutingCapacityLimitedIfNoAvailable(c, err)
				}
				h.errorResponse(c, cls.Status, cls.ErrType, cls.Message)
				return
			}
			if lastFailoverErr != nil {
				if wallet := cliSpeech(c); wallet != nil {
					wallet.markConfirmedUpstreamRejection(lastFailoverErr.StatusCode, lastFailoverErr.ResponseBody)
				}
				h.handleFailoverExhausted(c, lastFailoverErr, false)
			} else {
				if wallet := cliSpeech(c); wallet != nil {
					wallet.markUncertain()
				}
				h.errorResponse(c, http.StatusBadGateway, "api_error", "Upstream request failed")
			}
			return
		}
		if selection == nil || selection.Account == nil {
			cls := classifyNoAccountErrorFromGin(c, h.gatewayService, apiKey, reqModel, reqModel, noAccountPlatform)
			if !cls.ModelNotFound {
				markOpsRoutingCapacityLimited(c)
			}
			h.errorResponse(c, cls.Status, cls.ErrType, cls.Message)
			return
		}
		account := selection.Account
		if rejectSelectedAccountIfModerated(c, account.ID, selectionReleaseFunc(selection), h.openAISecurityAuditError) {
			return
		}
		setOpsSelectedAccount(c, account.ID, account.Platform)

		accountReleaseFunc, slotResult := h.acquireResponsesAccountSlot(c, apiKey.GroupID, "", selection, false, &streamStarted, reqLog)
		if slotResult == openAISlotAcquireProfitVetoed {
			if !recordOpenAIProfitVeto(failedAccountIDs, account.ID, &profitVetoCount) {
				h.handleOpenAIProfitVetoExhausted(c, streamStarted, reqLog, profitVetoCount)
				return
			}
			continue
		}
		if slotResult != openAISlotAcquireOK {
			return
		}

		service.SetOpsLatencyMs(c, service.OpsRoutingLatencyMsKey, time.Since(routingStart).Milliseconds())
		forwardStart := time.Now()

		forwardBody := body
		if channelMapping.Mapped {
			forwardBody = h.gatewayService.ReplaceModelInBody(body, channelMapping.MappedModel)
		}
		writerSizeBeforeForward := c.Writer.Size()
		if wallet := cliSpeech(c); wallet != nil {
			wallet.markDispatched(c)
		}
		result, err := func() (*service.OpenAIForwardResult, error) {
			defer func() {
				if accountReleaseFunc != nil {
					accountReleaseFunc()
				}
			}()
			return h.gatewayService.ForwardOpenAIAudioSpeech(c.Request.Context(), c, account, forwardBody, "")
		}()

		forwardDurationMs := time.Since(forwardStart).Milliseconds()
		upstreamLatencyMs, _ := getContextInt64(c, service.OpsUpstreamLatencyMsKey)
		responseLatencyMs := forwardDurationMs
		if upstreamLatencyMs > 0 && forwardDurationMs > upstreamLatencyMs {
			responseLatencyMs = forwardDurationMs - upstreamLatencyMs
		}
		service.SetOpsLatencyMs(c, service.OpsResponseLatencyMsKey, responseLatencyMs)

		if err != nil {
			var failoverErr *service.UpstreamFailoverError
			if errors.As(err, &failoverErr) {
				if c.Writer.Size() != writerSizeBeforeForward {
					if wallet := cliSpeech(c); wallet != nil {
						wallet.markUncertain()
					}
					h.handleFailoverExhausted(c, failoverErr, true)
					return
				}
				h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, reqModel, false, result), false, nil, err)
				if failoverClientGone(c) {
					if wallet := cliSpeech(c); wallet != nil {
						wallet.markUncertain()
					}
					return
				}
				h.gatewayService.RecordOpenAIAccountSwitch()
				failedAccountIDs[account.ID] = struct{}{}
				lastFailoverErr = failoverErr
				if switchCount >= maxAccountSwitches {
					if wallet := cliSpeech(c); wallet != nil {
						wallet.markConfirmedUpstreamRejection(failoverErr.StatusCode, failoverErr.ResponseBody)
					}
					h.handleFailoverExhausted(c, failoverErr, false)
					return
				}
				switchCount++
				continue
			}
			h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, reqModel, false, result), false, nil, err)
			if c.Writer.Size() == writerSizeBeforeForward {
				if wallet := cliSpeech(c); wallet != nil {
					wallet.markUncertain()
				}
				h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Upstream request failed")
			} else if wallet := cliSpeech(c); wallet != nil {
				// Never infer rejection from the rewritten client buffer; rely strictly on raw upstream evidence.
				if rej, ok := service.GetUpstreamRawRejection(c); ok {
					wallet.markConfirmedUpstreamRejection(rej.StatusCode, rej.RawBody)
				} else {
					wallet.markUncertain()
				}
			}
			reqLog.Warn("openai_audio_speech.forward_failed",
				zap.Int64("account_id", account.ID),
				zap.Error(err),
			)
			return
		}

		h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, reqModel, false, result), true, nil)
		if wallet := cliSpeech(c); wallet != nil {
			wallet.settle(c, account, result.UpstreamModel, result.AudioUsage)
			return
		}
		userAgent := c.GetHeader("User-Agent")
		clientIP := ip.GetClientIP(c)
		requestPayloadHash := service.HashUsageRequestPayload(body)
		inboundEndpoint := GetInboundEndpoint(c)
		upstreamEndpoint := GetUpstreamEndpoint(c, account.Platform)
		quotaPlatform := service.QuotaPlatform(c.Request.Context(), apiKey)
		sessionID := service.ExtractClientSessionID(c)

		channelUsageFields := clientRequestedUsageFields(c, channelMapping, reqModel, result.UpstreamModel)
		h.submitMandatoryUsageRecordTask(c.Request.Context(), func(ctx context.Context) {
			if err := h.gatewayService.RecordUsage(ctx, &service.OpenAIRecordUsageInput{
				Result:             result,
				APIKey:             apiKey,
				User:               apiKey.User,
				Account:            account,
				Subscription:       subscription,
				InboundEndpoint:    inboundEndpoint,
				UpstreamEndpoint:   upstreamEndpoint,
				UserAgent:          userAgent,
				IPAddress:          clientIP,
				RequestPayloadHash: requestPayloadHash,
				APIKeyService:      h.apiKeyService,
				QuotaPlatform:      quotaPlatform,
				SessionID:          sessionID,
				ChannelUsageFields: channelUsageFields,
				PricingAt:          pricingAt,
			}); err != nil {
				logger.L().With(
					zap.String("component", "handler.openai_gateway.audio_speech"),
					zap.Int64("user_id", subject.UserID),
					zap.Int64("api_key_id", apiKey.ID),
					zap.Any("group_id", apiKey.GroupID),
					zap.String("model", reqModel),
					zap.Int64("account_id", account.ID),
				).Error("openai_audio_speech.record_usage_failed", zap.Error(err))
			}
		})
		return
	}
}
